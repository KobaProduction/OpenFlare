// Copyright 2025 linux.do
// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

// Package cmd 提供 CLI 命令入口
package cmd

import (
	"context"
	"log"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/Rain-kl/Wavelet/internal/infra/task"
	"github.com/Rain-kl/Wavelet/internal/infra/task/scheduler"
	"github.com/Rain-kl/Wavelet/internal/infra/task/worker"
	"github.com/Rain-kl/Wavelet/internal/platform/bootstrap"
	"github.com/Rain-kl/Wavelet/internal/router"
	"github.com/spf13/cobra"
)

const valkeyRecoveryStartupTimeout = 2 * time.Minute

var allCmd = &cobra.Command{
	Use:   "all",
	Short: "Start API, Worker and Scheduler together",
	Run: func(_ *cobra.Command, _ []string) {
		log.Println("[All] Starting API, Worker and Scheduler")
		bootstrap.RegisterAll()

		// In the dedicated single-process deployment, reconcile a confirmed
		// broker reset before accepting requests or starting task consumers.
		recoveryCtx, cancelRecovery := context.WithTimeout(context.Background(), valkeyRecoveryStartupTimeout)
		err := task.ReconcileValkeyRecovery(recoveryCtx)
		cancelRecovery()
		if err != nil {
			log.Fatalf("[All] Valkey recovery reconciliation failed: %v", err)
		}
		runBootstrap(bootstrap.Options{API: true})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var wg sync.WaitGroup

		// 启动 API HTTP 服务
		wg.Go(func() {
			log.Println("[All] Starting API service")
			router.Serve(func() {
				printStartupBanner(startupState{mode: "API + Worker + Scheduler", relationalDB: latestMigrationState.relationalDB, clickHouseDB: latestMigrationState.clickHouseDB, listensForHTTP: true})
				go func() {
					if !task.WaitForValkeyRecovery(ctx) {
						return
					}
					log.Println("[All] Valkey reset detected; gracefully restarting to reconcile lost tasks")
					// The API, worker and scheduler already implement SIGTERM shutdown.
					if err := signalSelfForRecovery(); err != nil {
						log.Fatalf("[All] signal recovery shutdown failed: %v", err)
					}
				}()
			})
		})

		// 启动 Asynq Worker 任务处理服务
		wg.Go(func() {
			log.Println("[All] Starting Worker service")
			if err := worker.StartWorker(); err != nil {
				log.Fatalf("[All] Failed to start Worker: %v", err)
			}
		})

		// 启动 Asynq 定时任务调度器
		wg.Go(func() {
			log.Println("[All] Starting Scheduler service")
			if err := scheduler.StartScheduler(); err != nil {
				log.Fatalf("[All] Failed to start Scheduler: %v", err)
			}
		})

		wg.Wait()
	},
}

func signalSelfForRecovery() error {
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		return err
	}
	return process.Signal(syscall.SIGTERM)
}
