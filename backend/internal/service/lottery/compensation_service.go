package lottery

import (
	"context"
	"errors"
	"fmt"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"
	"go-fiber-starter/pkg/logger"
)

const compensationTaskDrawPrize = "drawPrize"

type compensationTask func(context.Context, config.CompensationJobConfig) error

var compensationTaskRegistry = map[string]compensationTask{
	compensationTaskDrawPrize: compensatePreviousDrawPrizes,
}

func RunCompensationJob(ctx context.Context, job config.CompensationJobConfig) error {
	task, ok := compensationTaskRegistry[job.Type]
	if !ok {
		return fmt.Errorf("未知补偿任务类型: %s", job.Type)
	}
	return task(ctx, job)
}

func compensatePreviousDrawPrizes(ctx context.Context, job config.CompensationJobConfig) error {
	offsetDays := job.TargetDateOffsetDays
	if offsetDays <= 0 {
		offsetDays = 1
	}

	targetDate := time.Now().AddDate(0, 0, -offsetDays)
	var failures []error
	for _, definition := range ListDefinitions() {
		if !definition.Enabled {
			continue
		}
		if err := compensateDefinitionDrawPrize(ctx, definition, targetDate); err != nil {
			failures = append(failures, fmt.Errorf("%s %s 补偿失败: %w", definition.Code, targetDate.Format(time.DateOnly), err))
		}
	}
	return errors.Join(failures...)
}

func compensateDefinitionDrawPrize(ctx context.Context, definition Definition, targetDate time.Time) error {
	start := normalizeDateOnly(targetDate)
	if marketClosed(start) {
		return nil
	}
	var draws []model.DrawResult
	if err := db.DB.Preload("PrizeDetails").Where("lottery_code = ? AND draw_date >= ? AND draw_date < ?", definition.Code, start, start.AddDate(0, 0, 1)).
		Limit(2).Find(&draws).Error; err != nil {
		return err
	}

	var issue string
	switch len(draws) {
	case 0:
		expected, shouldCheck, err := resolveCompensationIssue(definition, targetDate)
		if err != nil || !shouldCheck {
			return err
		}
		issue = expected
	case 1:
		// 开奖写入后可能还没完成判奖。先用已有号码补判，不能依赖再次请求成功。
		draw := draws[0]
		issue = resolveValue(providerIssue(draw), draw.Issue)
		if issueConflict(draw) == "" && draw.RedNumbers != "" && draw.BlueNumbers != "" {
			if err := settleSyncedIssue(definition, issue, true); err != nil {
				return err
			}
			logIssueSettlement(definition.Code, issue, draw.DrawDate)
			if len(draw.PrizeDetails) > 0 {
				return nil
			}
		}
	default:
		return fmt.Errorf("%s 同日存在多条开奖，暂不自动补判", definition.Code)
	}

	result, err := SyncDrawIssue(ctx, definition.Code, issue)
	if err != nil {
		return err
	}
	if result != nil && result.Draw != nil {
		logIssueSettlement(definition.Code, issue, result.Draw.DrawDate)
		logger.Info("已补全 %s 第 %s 期开奖数据", definition.Code, issue)
		return nil
	}
	logger.Info("已检查 %s 第 %s 期开奖数据，第三方暂未返回可补全内容", definition.Code, issue)
	return nil
}

func resolveCompensationIssue(definition Definition, targetDate time.Time) (string, bool, error) {
	schedule, err := parseDrawSchedule(definition)
	if err != nil {
		return "", false, err
	}

	drawAt := schedule.atDate(targetDate)
	if !schedule.matches(drawAt) {
		return "", false, nil
	}

	anchor, ok, err := parseConfiguredAnchor(definition, schedule)
	if err != nil || !ok {
		return "", false, err
	}

	issue, err := resolveIssueByDrawAt(anchor, drawAt, schedule)
	if err != nil {
		return "", false, err
	}
	return issue, true, nil
}
