package lottery

import (
	"context"
	"sync"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"
	"go-fiber-starter/pkg/logger"

	"github.com/robfig/cron/v3"
)

func startSyncLoop(ctx context.Context) {
	scheduler := cron.New(cron.WithSeconds())

	registerCompensationJobs(ctx, scheduler)
	registerOfficialJobs(ctx, scheduler)
	registerSyncJobs(ctx, scheduler, time.Now)

	for _, definition := range ListDefinitions() {
		code := definition.Code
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

func registerSyncJobs(ctx context.Context, scheduler *cron.Cron, now func() time.Time) {
	// 两个彩种默认同一秒触发，串行执行以免争抢 SQLite 写锁。
	var syncLock sync.Mutex
	for _, def := range ListDefinitions() {
		if !def.Enabled || !def.Sync.Enabled || def.Sync.Cron == "" {
			logger.Info("%s 极速定时同步未启用，彩种开关=%t，同步开关=%t，计划=%q", def.Code, def.Enabled, def.Sync.Enabled, def.Sync.Cron)
			continue
		}
		_, err := scheduler.AddFunc(def.Sync.Cron, func() {
			syncLock.Lock()
			defer syncLock.Unlock()
			runScheduledSync(ctx, def, now())
		})
		if err != nil {
			logger.Warn("忽略非法同步 cron 配置 %s: %v", def.Code, err)
			continue
		}
		logger.Info("%s 极速定时同步已注册，计划=%s", def.Code, def.Sync.Cron)
	}
}

func runScheduledSync(ctx context.Context, def Definition, now time.Time) {
	if marketClosed(now) {
		return
	}
	result, err := SyncLatestDraw(ctx, def.Code, "")
	if err != nil {
		logger.Error("极速定时同步或判奖失败 %s: %v", def.Code, err)
		return
	}
	if result == nil || result.Draw == nil {
		logger.Info("已检查 %s，极速暂无可用开奖号码", def.Code)
		return
	}
	draw := result.Draw
	if schedule, err := parseDrawSchedule(def); err == nil && schedule.matches(now) && !now.Before(schedule.atDate(now)) && !normalizeDateOnly(draw.DrawDate).Equal(normalizeDateOnly(now)) {
		logger.Warn("%s 极速尚未返回 %s 开奖，本次收到 %s 第 %s 期", def.Code, now.Format(time.DateOnly), draw.DrawDate.Format(time.DateOnly), draw.Issue)
	}
	logIssueSettlement(def.Code, draw.Issue, draw.DrawDate)
}

func logIssueSettlement(code, issue string, day time.Time) {
	var counts []struct {
		Status string
		Total  int64
	}
	if err := db.DB.Model(&model.Ticket{}).Select("status, COUNT(*) AS total").
		Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).
		Group("status").Scan(&counts).Error; err != nil {
		logger.Warn("读取 %s %s 判奖统计失败: %v", code, issue, err)
		return
	}
	totals := map[string]int64{}
	for _, count := range counts {
		totals[count.Status] = count.Total
	}
	logger.Info("%s %s 第 %s 期判奖统计，中奖 %d 张，未中奖 %d 张，待判 %d 张", code, day.Format(time.DateOnly), issue, totals[TicketStatusWon], totals[TicketStatusNotWon], totals[TicketStatusPending])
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
