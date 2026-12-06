// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9/maintnotifications"
)

func TestRedisMaintNotificationsConfig(t *testing.T) {
	for _, test := range []struct {
		name    string
		enabled bool
		want    maintnotifications.Mode
	}{
		{name: "disabled by default", enabled: false, want: maintnotifications.ModeDisabled},
		{name: "auto when enabled", enabled: true, want: maintnotifications.ModeAuto},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := redisMaintNotificationsConfig(test.enabled)
			if cfg.Mode != test.want {
				t.Fatalf("maintenance notifications mode = %v, want %v", cfg.Mode, test.want)
			}
		})
	}
}

func TestWaitForRedisRecoversAfterTransientFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	attempts := 0
	err := waitForRedis(ctx, func(context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("dependency not ready")
		}
		return nil
	}, time.Millisecond)
	if err != nil || attempts != 3 {
		t.Fatalf("waitForRedis transient failure: attempts=%d err=%v; want 3, nil", attempts, err)
	}
}

func TestWaitForRedisStopsAtDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := waitForRedis(ctx, func(context.Context) error {
		return errors.New("dependency not ready")
	}, time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waitForRedis deadline: err=%v; want context.DeadlineExceeded", err)
	}
}
