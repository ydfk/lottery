package lottery

import (
	"encoding/json"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"gorm.io/gorm"
)

func normalizeLocalScheduleDates(definition Definition) error {
	schedule, err := parseDrawSchedule(definition)
	if err != nil {
		return err
	}

	if err := cleanupUnfinalDraws(definition); err != nil {
		return err
	}

	if _, _, err := parseConfiguredAnchor(definition, schedule); err != nil {
		return err
	}

	return db.DB.Transaction(func(tx *gorm.DB) error {
		if err := normalizeDrawResultDates(tx, definition); err != nil {
			return err
		}
		if err := repairHistoricalIssues(tx, definition); err != nil {
			return err
		}
		if err := completeStoredPrizes(tx, definition.Code); err != nil {
			return err
		}
		return normalizeRecommendationDates(tx, definition)
	})
}

func cleanupUnfinalDraws(definition Definition) error {
	draws := make([]model.DrawResult, 0)
	if err := db.DB.Where("lottery_code = ?", definition.Code).Find(&draws).Error; err != nil {
		return err
	}

	issues := make(map[string]struct{}, len(draws))
	for _, draw := range draws {
		if !isUnfinalDrawResult(draw) {
			continue
		}
		issues[draw.Issue] = struct{}{}
	}
	for issue := range issues {
		if err := cleanupUnfinalDrawByIssue(definition.Code, issue); err != nil {
			return err
		}
	}
	return nil
}

func normalizeDrawResultDates(tx *gorm.DB, definition Definition) error {
	items := make([]model.DrawResult, 0)
	if err := tx.Where("lottery_code = ?", definition.Code).Find(&items).Error; err != nil {
		return err
	}

	for _, item := range items {
		// 旧记录也保留数据源提供的开奖日，避免重启时按固定星期再次错位。
		var payload map[string]any
		var expectedDrawDate time.Time
		if json.Unmarshal([]byte(item.RawPayload), &payload) == nil {
			providerDate := parseDrawDate(extractString(payload, "opendate", "awardtime", "drawdate"))
			if !providerDate.IsZero() {
				expectedDrawDate = resolveDrawDateForSave(definition, item.Issue, time.Time{}, providerDate)
			}
		}
		if expectedDrawDate.IsZero() {
			// 无原始开奖日时，保留已有日期，避免用日历推算值反复改写历史数据。
			if !item.DrawDate.IsZero() {
				continue
			}
			date, ok, err := resolveLocalDrawByIssue(definition, item.Issue)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			expectedDrawDate = date
		}
		if sameDateTime(item.DrawDate, expectedDrawDate) {
			continue
		}
		updateDrawDate(&item, expectedDrawDate)
		if err := tx.Model(&item).
			Select("DrawDate", "Official", "VerificationStatus", "VerificationMessage", "VerificationAttempt").
			Updates(&item).Error; err != nil {
			return err
		}
	}
	return nil
}

func normalizeRecommendationDates(tx *gorm.DB, definition Definition) error {
	items := make([]model.Recommendation, 0)
	if err := tx.Where("lottery_code = ?", definition.Code).Find(&items).Error; err != nil {
		return err
	}

	for _, item := range items {
		// 已保存的推荐日期是判断旧期号是否错位的依据，不能在冲突未解决时覆盖。
		if item.DrawDate != nil && !item.DrawDate.IsZero() {
			continue
		}
		expectedDrawDate, ok, err := resolveLocalDrawByIssue(definition, item.Issue)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := tx.Model(&model.Recommendation{}).
			Where("id = ?", item.Id).
			Update("draw_date", expectedDrawDate).Error; err != nil {
			return err
		}
	}
	return nil
}

func sameDateTime(left time.Time, right time.Time) bool {
	if left.IsZero() && right.IsZero() {
		return true
	}
	return left.In(time.Local).Equal(right.In(time.Local))
}

// 更换开奖日后旧快照仍可供对照，但不能继续沿用其核对结论或用于新结算。
func updateDrawDate(draw *model.DrawResult, date time.Time) {
	changed := !normalizeDateOnly(draw.DrawDate).Equal(normalizeDateOnly(date))
	draw.DrawDate = date
	if !changed {
		return
	}
	draw.VerificationStatus = ""
	draw.VerificationMessage = ""
	draw.VerificationAttempt = nil
	if draw.Official != nil {
		draw.Official.RefreshFailed = true
		draw.VerificationMessage = "开奖日期已更正，请重新核对官方公告。"
	}
}
