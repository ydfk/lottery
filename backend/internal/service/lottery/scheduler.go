package lottery

import (
	"context"
	"time"

	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/logger"

	"github.com/robfig/cron/v3"
)

func startSyncLoop(ctx context.Context) {
	scheduler := cron.New(cron.WithSeconds())

	registerCompensationJobs(ctx, scheduler)
	registerOfficialJobs(ctx, scheduler)

	for _, definition := range ListDefinitions() {
		code := definition.Code
		if definition.Enabled && definition.Sync.Enabled && definition.Sync.Cron != "" {
			_, err := scheduler.AddFunc(definition.Sync.Cron, func() {
				if marketClosed(time.Now()) {
					return
				}
				result, syncErr := SyncLatestDraw(ctx, code, "")
				if syncErr != nil {
					logger.Error("定时同步 %s 失败: %v", code, syncErr)
					return
				}
				if result != nil && result.SyncedCount > 0 {
					logger.Info("已按计划同步 %s 当期开奖", code)
					return
				}
				logger.Info("已检查 %s 当期开奖，当前暂无可入库号码", code)
			})
			if err != nil {
				logger.Warn("忽略非法同步 cron 配置 %s: %v", code, err)
			}
		}

		if definition.Enabled && definition.Recommendation.Enabled && definition.Recommendation.Cron != "" {
			_, err := scheduler.AddFunc(definition.Recommendation.Cron, func() {
				users, userErr := loadSchedulerUsers()
				if userErr != nil {
					logger.Error("加载推荐用户 %s 失败: %v", code, userErr)
					return
				}
				for _, user := range users {
					if _, recommendationErr := GenerateRecommendation(ctx, code, 0, user.Id.String()); recommendationErr != nil {
						logger.Error("定时生成推荐 %s/%s 失败: %v", code, user.Username, recommendationErr)
					}
				}
				logger.Info("已按计划生成 %s 推荐", code)
			})
			if err != nil {
				logger.Warn("忽略非法推荐 cron 配置 %s: %v", code, err)
			}
		}
	}

	scheduler.Start()
	<-ctx.Done()
	stopContext := scheduler.Stop()
	<-stopContext.Done()
}

func registerCompensationJobs(ctx context.Context, scheduler *cron.Cron) {
	if !config.Current.Compensation.Enabled {
		return
	}

	for _, item := range config.Current.Compensation.Jobs {
		job := item
		if !job.Enabled || job.Cron == "" || job.Type == "" {
			continue
		}
		_, err := scheduler.AddFunc(job.Cron, func() {
			if runErr := RunCompensationJob(ctx, job); runErr != nil {
				logger.Error("补偿任务 %s 执行失败: %v", job.Name, runErr)
				return
			}
			logger.Info("补偿任务 %s 执行完成", job.Name)
		})
		if err != nil {
			logger.Warn("忽略非法补偿 cron 配置 %s: %v", job.Name, err)
		}
	}
}

func scheduledOfficialJobs() map[string]string {
	jobs := make(map[string]string)
	for _, lottery := range config.Current.Lotteries {
		if !lottery.Enabled || (lottery.Code != "ssq" && lottery.Code != "dlt") {
			continue
		}
		// 旧配置沿用极速同步开关，避免在已关闭定时同步的环境中新增请求。
		rule := lottery.OfficialVerification
		if rule == nil {
			rule = &config.OfficialVerificationConfig{Enabled: lottery.Sync.Enabled}
		}
		if rule.Enabled {
			jobs[lottery.Code] = resolveValue(rule.Cron, "0 30 3,8,22 * * *")
		}
	}
	return jobs
}

func registerOfficialJobs(ctx context.Context, scheduler *cron.Cron) {
	for code, schedule := range scheduledOfficialJobs() {
		_, err := scheduler.AddFunc(schedule, func() {
			now := time.Now()
			refreshMarketClosures(ctx, now)
			if err := verifyScheduledDraw(ctx, code, now); err != nil {
				logger.Warn("定时核对 %s 开奖失败: %v", code, err)
			}
		})
		if err != nil {
			logger.Warn("忽略非法官方核对 cron 配置 %s: %v", code, err)
		}
	}
}
