package lottery

import (
	"fmt"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 同步后按实际入库的期号判奖。补偿复用已有开奖时，只补判未完成的票据和推荐。
func settleSyncedIssue(def Definition, issue string, pendingOnly bool) error {
	return db.DB.Transaction(func(tx *gorm.DB) error {
		var draws []model.DrawResult
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("PrizeDetails").
			Where("lottery_code = ? AND issue IN ?", def.Code, issueAliases(def.Code, issue)).Find(&draws).Error; err != nil {
			return err
		}
		if len(draws) != 1 || issueConflict(draws[0]) != "" || draws[0].RedNumbers == "" || draws[0].BlueNumbers == "" {
			return fmt.Errorf("%s %s 开奖缺失或存在冲突，暂不判奖", def.Code, issue)
		}
		draw := draws[0]
		affected := map[string]bool{}
		if !draw.DrawDate.IsZero() && def.DrawSchedule.AnchorIssue != "" && (def.Code == "ssq" || def.Code == "dlt") {
			if err := repairResyncedPurchases(tx, def, nil, affected, draw.DrawDate); err != nil {
				return err
			}
		}
		// 迁移过的票据可能已有旧期判奖结果，须强制重算。
		return settleStoredPurchases(tx, draw, pendingOnly && len(affected) == 0)
	})
}
