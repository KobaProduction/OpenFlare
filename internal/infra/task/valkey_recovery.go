// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package task

import (
	"context"
	"errors"
	"fmt"
	"time"

	db "github.com/Rain-kl/Wavelet/internal/infra/persistence"
	"github.com/Rain-kl/Wavelet/internal/repository"
	"github.com/Rain-kl/Wavelet/pkg/logger"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// The dedicated Valkey lifecycle publishes a unique quarantine event before
// allowing connections. This is intentionally not an ordinary cache key.
const (
	valkeyRecoveryKey          = "openflare:valkey:recovery"
	valkeyRecoveryPollInterval = 5 * time.Second
	valkeyRecoveryProbeTimeout = 3 * time.Second
)

// ReconcileValkeyRecovery must run before the sole fused server starts API,
// workers or scheduler. Missing tasks are recorded, not blindly re-enqueued.
func ReconcileValkeyRecovery(ctx context.Context) error {
	if db.Redis == nil {
		return nil
	}
	event, err := db.Redis.Get(ctx, valkeyRecoveryKey).Result()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read Valkey recovery event: %w", err)
	}
	inspector := asynq.NewInspectorFromRedisClient(db.Redis)
	queues, err := inspector.Queues()
	if err != nil {
		return fmt.Errorf("inspect queues after Valkey recovery: %w", err)
	}

	const pageSize = 100
	var after uint64
	var lost int
	for {
		executions, err := repository.ListUnfinishedTaskExecutionsAfter(ctx, after, pageSize)
		if err != nil {
			return fmt.Errorf("list unfinished tasks after Valkey recovery: %w", err)
		}
		for _, execution := range executions {
			if err := ctx.Err(); err != nil {
				return err
			}
			after = execution.ID
			present := false
			for _, queue := range queues {
				_, err := inspector.GetTaskInfo(queue, execution.TaskID)
				if err == nil {
					present = true
					break
				}
				if !errors.Is(err, asynq.ErrTaskNotFound) && !errors.Is(err, asynq.ErrQueueNotFound) {
					return fmt.Errorf("inspect task %s after Valkey recovery: %w", execution.TaskID, err)
				}
			}
			if present {
				continue
			}
			changed, err := repository.MarkLostTaskExecution(ctx, execution, event, time.Now())
			if err != nil {
				return fmt.Errorf("record missing task %s: %w", execution.TaskID, err)
			}
			if !changed {
				return fmt.Errorf("task %s changed during offline recovery", execution.TaskID)
			}
			lost++
		}
		if len(executions) < pageSize {
			break
		}
	}

	// Acknowledge only this event, only after durable SQL writes. If the
	// broker failed again, leave the newer event for the next startup.
	acknowledged, err := db.Redis.Eval(ctx,
		"if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) else return 0 end",
		[]string{valkeyRecoveryKey}, event).Int()
	if err != nil {
		return fmt.Errorf("acknowledge Valkey recovery: %w", err)
	}
	if acknowledged != 1 {
		return errors.New("valkey recovery event changed during reconciliation")
	}
	logger.WarnF(ctx, "[TaskRecovery] Valkey reset %s: %d missing task records marked failed; no automatic replay; unstarted scheduled tasks may not have execution records", event, lost)
	return nil
}

// WaitForValkeyRecovery waits for a new reset event during the fused process
// lifecycle. Ordinary disconnects or clean pressure restarts do not trigger it.
func WaitForValkeyRecovery(ctx context.Context) bool {
	if db.Redis == nil {
		return false
	}
	ticker := time.NewTicker(valkeyRecoveryPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			probe, cancel := context.WithTimeout(ctx, valkeyRecoveryProbeTimeout)
			count, err := db.Redis.Exists(probe, valkeyRecoveryKey).Result()
			cancel()
			if err == nil && count > 0 {
				return true
			}
		}
	}
}
