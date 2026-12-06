// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package task

import (
	"context"
	"testing"
	"time"

	db "github.com/Rain-kl/Wavelet/internal/infra/persistence"
	"github.com/Rain-kl/Wavelet/internal/model"
	"github.com/Rain-kl/Wavelet/internal/repository"
	"github.com/Rain-kl/Wavelet/internal/testhelper"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func TestReconcileValkeyRecovery(t *testing.T) {
	_, _, cleanup := testhelper.SetupTestEnvironment(t)
	t.Cleanup(cleanup)
	ctx := context.Background()
	const event = "./.openflare-quarantine.Abc123"
	cases := []struct {
		id      string
		status  model.TaskExecutionStatus
		want    model.TaskExecutionStatus
		present bool
	}{
		{"missing-pending", model.TaskExecutionStatusPending, model.TaskExecutionStatusFailed, false},
		{"missing-running", model.TaskExecutionStatusRunning, model.TaskExecutionStatusFailed, false},
		{"present-pending", model.TaskExecutionStatusPending, model.TaskExecutionStatusPending, true},
		{"already-succeeded", model.TaskExecutionStatusSucceeded, model.TaskExecutionStatusSucceeded, false},
	}
	client := asynq.NewClientFromRedisClient(db.Redis)
	for _, c := range cases {
		record := &model.TaskExecution{TaskID: c.id, TaskType: "test:recovery", Status: c.status, Retryable: true, Payload: "test-payload", Log: "durable-log"}
		if err := repository.CreateTaskExecution(ctx, record); err != nil {
			t.Fatal(err)
		}
		if c.present {
			if _, err := client.Enqueue(asynq.NewTask("test:recovery", nil), asynq.TaskID(c.id), asynq.Queue("recovery-test")); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := ReconcileValkeyRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := repository.GetTaskExecutionByTaskID(ctx, "missing-pending")
	if err != nil || before.Status != model.TaskExecutionStatusPending {
		t.Fatalf("without reset event: record=%+v err=%v; want pending", before, err)
	}

	if err := db.Redis.Set(ctx, valkeyRecoveryKey, event, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileValkeyRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileValkeyRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Redis.Get(ctx, valkeyRecoveryKey).Err(); err != redis.Nil {
		t.Errorf("recovery event after reconciliation: %v; want redis.Nil", err)
	}
	for _, c := range cases {
		record, err := repository.GetTaskExecutionByTaskID(ctx, c.id)
		if err != nil {
			t.Fatal(err)
		}
		if record.Status != c.want {
			t.Errorf("task %s status = %s; want %s", c.id, record.Status, c.want)
		}
		if record.Payload != "test-payload" || record.Log != "durable-log" {
			t.Errorf("task %s lost durable payload/log", c.id)
		}
		if c.want == model.TaskExecutionStatusFailed && (record.Retryable || record.FinishedAt == nil || record.ErrorMessage == "") {
			t.Errorf("task %s not safely accounted: %+v", c.id, record)
		}
		if c.want != model.TaskExecutionStatusFailed && !record.Retryable {
			t.Errorf("task %s unexpectedly lost retry policy", c.id)
		}
	}
}

func TestReconcileValkeyRecoveryKeepsEventOnSQLFailure(t *testing.T) {
	database, _, cleanup := testhelper.SetupTestEnvironment(t)
	t.Cleanup(cleanup)
	ctx := context.Background()
	if err := db.Redis.Set(ctx, valkeyRecoveryKey, "test-event", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrator().DropTable(&model.TaskExecution{}); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileValkeyRecovery(ctx); err == nil {
		t.Fatal("ReconcileValkeyRecovery with missing SQL table succeeded; want error")
	}
	if value, err := db.Redis.Get(ctx, valkeyRecoveryKey).Result(); err != nil || value != "test-event" {
		t.Errorf("recovery event = %q, %v; want unchanged event", value, err)
	}
}

func TestWaitForValkeyRecovery(t *testing.T) {
	_, _, cleanup := testhelper.SetupTestEnvironment(t)
	t.Cleanup(cleanup)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if WaitForValkeyRecovery(ctx) {
		t.Fatal("WaitForValkeyRecovery without event returned true")
	}
	if err := db.Redis.Set(context.Background(), valkeyRecoveryKey, "test-event", 0).Err(); err != nil {
		t.Fatal(err)
	}
	recoveryCtx, stop := context.WithTimeout(context.Background(), 7*time.Second)
	defer stop()
	if !WaitForValkeyRecovery(recoveryCtx) {
		t.Fatal("WaitForValkeyRecovery with event returned false")
	}
}
