package lottery

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/logger"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 只修复旧同步逻辑覆盖的期号。原始期号、开奖日和号码必须能互相印证。
func historicalIssue(def Definition, draw model.DrawResult) string {
	issue := providerIssue(draw)
	if issue == "" || issue[4:] == "000" || draw.DrawDate.IsZero() || issue[:4] != draw.DrawDate.In(time.Local).Format("2006") {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal([]byte(draw.RawPayload), &payload) != nil {
		return ""
	}
	rawDay := extractString(payload, "opendate", "awardtime", "drawdate")
	day := parseDrawDate(rawDay)
	if rawDay == "" {
		expected, ok, err := resolveLocalDrawByIssue(def, issue)
		if err != nil || !ok {
			return ""
		}
		day = expected
	}
	if day.IsZero() || !normalizeDateOnly(day).Equal(normalizeDateOnly(draw.DrawDate)) || marketClosed(day) {
		return ""
	}
	red, blue := officialNumbers(draw.RedNumbers), officialNumbers(draw.BlueNumbers)
	if def.Code == "ssq" && (len(blue) != 1 || !isValidSSQEntry(red, blue[0])) || def.Code == "dlt" && !isValidDLTEntry(red, blue) {
		return ""
	}
	if extractString(payload, "number", "awardnum") != "" {
		game := model.LotteryType{Code: def.Code, RedCount: def.RedCount, BlueCount: def.BlueCount}
		reds, blues := parseDrawNumbers(game, payload)
		if reds != draw.RedNumbers || blues != draw.BlueNumbers {
			return ""
		}
	} else if expected, ok, err := resolveLocalDrawByIssue(def, issue); err != nil || !ok || !normalizeDateOnly(expected).Equal(normalizeDateOnly(day)) {
		return ""
	}
	return issue
}

type historyCorrection struct {
	draw     model.DrawResult
	from, to string
}

var errHistoryConflict = errors.New("目标期号已有不同的开奖或购买记录")

// 启动时在日期修复的同一事务内执行。先释放被占用的期号，全部就位后再重算。
func repairHistoricalIssues(tx *gorm.DB, def Definition) error {
	if def.Code != "ssq" && def.Code != "dlt" {
		return nil
	}
	var draws []model.DrawResult
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("lottery_code = ?", def.Code).Order("draw_date, issue").Find(&draws).Error; err != nil {
		return err
	}
	counts := make(map[string]int)
	for _, draw := range draws {
		counts[normalizeIssueByCode(def.Code, draw.Issue)]++
	}
	var pending []historyCorrection
	conflicts := 0
	for _, draw := range draws {
		from, to := normalizeIssueByCode(def.Code, draw.Issue), providerIssue(draw)
		if !validOfficialIssue(from) || to == "" || to == from {
			continue
		}
		if counts[from] != 1 || historicalIssue(def, draw) != to {
			conflicts++
			if err := markHistoryConflict(tx, draw); err != nil {
				return err
			}
			continue
		}
		pending = append(pending, historyCorrection{draw, from, to})
	}
	affected := map[string]bool{}
	repaired := 0
	for len(pending) > 0 {
		var blocked []historyCorrection
		for _, move := range pending {
			// 每次移动使用保存点，目标冲突时保留双方原记录。
			err := tx.Transaction(func(step *gorm.DB) error {
				if err := moveHistoricalDraw(step, move); err != nil {
					return err
				}
				return moveDatedPurchases(step, move, nil, nil)
			})
			if errors.Is(err, errHistoryConflict) || isUniqueConstraintError(err) {
				blocked = append(blocked, move)
				continue
			}
			if err != nil {
				return fmt.Errorf("修复 %s %s 到 %s: %w", def.Code, move.from, move.to, err)
			}
			repaired++
			affected[move.from], affected[move.to] = true, true
		}
		if len(blocked) == len(pending) {
			conflicts += len(blocked)
			for _, move := range blocked {
				if err := markHistoryConflict(tx, move.draw); err != nil {
					return err
				}
			}
			break
		}
		pending = blocked
	}
	if err := repairResyncedPurchases(tx, def, draws, affected, time.Time{}); err != nil {
		return err
	}
	for issue := range affected {
		if err := recalculateHistory(tx, def.Code, issue); err != nil {
			return fmt.Errorf("重算 %s %s: %w", def.Code, issue, err)
		}
	}
	logger.Info("%s 历史错期检查完成，修复开奖 %d 条，重算涉及 %d 个期号，仍需核实 %d 条", def.Code, repaired, len(affected), conflicts)
	return nil
}

func markHistoryConflict(tx *gorm.DB, draw model.DrawResult) error {
	message := issueConflict(draw) + "原始数据不足或目标记录冲突，未自动迁移，请核实票面期号。"
	if draw.VerificationStatus == verificationMismatch && draw.VerificationMessage == message {
		return nil
	}
	logger.Warn("%s %s 历史错期需人工核实", draw.LotteryCode, draw.Issue)
	draw.VerificationStatus = verificationMismatch
	draw.VerificationMessage = message
	if draw.Official != nil {
		draw.Official.RefreshFailed = true
	}
	return tx.Model(&draw).Select("VerificationStatus", "VerificationMessage", "Official").Updates(&draw).Error
}

func moveHistoricalDraw(tx *gorm.DB, move historyCorrection) error {
	draw := move.draw
	var targets []model.DrawResult
	if err := tx.Where("lottery_code = ? AND issue IN ?", draw.LotteryCode, issueAliases(draw.LotteryCode, move.to)).Find(&targets).Error; err != nil {
		return err
	}
	if len(targets) == 0 {
		// 旧公告是按旧期号查询的，不能随号码转到新一期。
		return tx.Model(&draw).Updates(map[string]any{
			"issue": move.to, "official": nil, "verification_status": "", "verification_message": "", "verification_attempt": nil,
		}).Error
	}
	target := targets[0]
	if len(targets) != 1 || issueConflict(target) != "" || !normalizeDateOnly(target.DrawDate).Equal(normalizeDateOnly(draw.DrawDate)) ||
		target.RedNumbers != draw.RedNumbers || target.BlueNumbers != draw.BlueNumbers {
		return errHistoryConflict
	}
	// 历史补拉已存入同一期时只合并完全相同的开奖，补齐缺失奖级，保留正确期号的公告。
	var prizes []model.DrawPrize
	if err := tx.Where("draw_result_id IN ?", []any{target.Id, draw.Id}).Find(&prizes).Error; err != nil {
		return err
	}
	levels := map[string]model.DrawPrize{}
	for _, prize := range prizes {
		if prize.DrawResultID == target.Id {
			levels[prize.PrizeName] = prize
		}
	}
	for _, prize := range prizes {
		if prize.DrawResultID != draw.Id {
			continue
		}
		if saved, ok := levels[prize.PrizeName]; ok {
			if saved.SingleBonus != prize.SingleBonus || saved.WinnerCount != prize.WinnerCount {
				return errHistoryConflict
			}
		} else if err := tx.Model(&prize).Update("draw_result_id", target.Id).Error; err != nil {
			return err
		}
	}
	if err := tx.Where("draw_result_id = ?", draw.Id).Delete(&model.DrawPrize{}).Error; err != nil {
		return err
	}
	return tx.Delete(&draw).Error
}

// 重新拉取开奖历史可能已覆盖错位行，但票据和推荐仍保留旧期号。
// 仅当旧版按星期推算的期号、原始开奖日和现有正确开奖三者吻合时才改号。
func repairResyncedPurchases(tx *gorm.DB, def Definition, draws []model.DrawResult, affected map[string]bool, onlyDay time.Time) error {
	schedule, err := parseDrawSchedule(def)
	if err != nil {
		return err
	}
	anchor, ok, err := parseConfiguredAnchor(def, schedule)
	if err != nil || !ok {
		return err
	}
	type datedIssue struct {
		Issue    string
		DrawDate time.Time
	}
	ticketQuery := tx.Model(&model.Ticket{}).Select("issue, manual_draw_date AS draw_date").Where("lottery_code = ? AND manual_draw_date IS NOT NULL", def.Code)
	recQuery := tx.Model(&model.Recommendation{}).Select("issue, draw_date").Where("lottery_code = ? AND draw_date IS NOT NULL", def.Code)
	// 定时同步只检查本次开奖日。仍需查同日其他开奖及旧期号冲突，避免错误迁移。
	if !onlyDay.IsZero() {
		start := normalizeDateOnly(onlyDay)
		if start.Year() != anchor.drawAt.Year() {
			return nil
		}
		legacy, err := legacyIssueOnDate(anchor, schedule, start)
		if err != nil {
			return err
		}
		end := start.AddDate(0, 0, 1)
		aliases := issueAliases(def.Code, legacy)
		ticketQuery = ticketQuery.Where("manual_draw_date >= ? AND manual_draw_date < ? AND issue IN ?", start, end, aliases)
		recQuery = recQuery.Where("draw_date >= ? AND draw_date < ? AND issue IN ?", start, end, aliases)
		if err := tx.Where("lottery_code = ?", def.Code).
			Where("(draw_date >= ? AND draw_date < ?) OR issue IN ?", start, end, aliases).
			Find(&draws).Error; err != nil {
			return err
		}
	}
	var tickets, recommendations []datedIssue
	if err := ticketQuery.Find(&tickets).Error; err != nil {
		return err
	}
	if err := recQuery.Find(&recommendations).Error; err != nil {
		return err
	}
	byDate := map[time.Time][]model.DrawResult{}
	occupied := map[string]bool{}
	for _, draw := range draws {
		day := normalizeDateOnly(draw.DrawDate)
		byDate[day] = append(byDate[day], draw)
		if issueConflict(draw) != "" {
			occupied[normalizeIssueByCode(def.Code, draw.Issue)] = true
		}
	}
	for _, record := range append(tickets, recommendations...) {
		day := normalizeDateOnly(record.DrawDate)
		candidates := byDate[day]
		if len(candidates) != 1 || day.Year() != anchor.drawAt.Year() {
			continue
		}
		draw := candidates[0]
		from, to := normalizeIssueByCode(def.Code, record.Issue), normalizeIssueByCode(def.Code, draw.Issue)
		if from == to || !validOfficialIssue(to) || occupied[from] || occupied[to] || !validOfficialIssue(from) || historicalIssue(def, draw) != to {
			continue
		}
		legacy, err := legacyIssueOnDate(anchor, schedule, day)
		if err != nil {
			return err
		}
		if legacy != from {
			continue
		}
		delete(byDate, day)
		err = tx.Transaction(func(step *gorm.DB) error {
			return moveDatedPurchases(step, historyCorrection{draw, from, to}, nil, nil)
		})
		if isUniqueConstraintError(err) {
			logger.Warn("%s %s 已补拉开奖，票据或推荐存在重复，保留原记录", def.Code, from)
			continue
		}
		if err != nil {
			return err
		}
		affected[to] = true
	}
	return nil
}

// 旧版在同一年内只累计固定开奖星期，忽略休市。
func legacyIssueOnDate(anchor drawAnchor, schedule drawSchedule, day time.Time) (string, error) {
	start, end, sign := normalizeDateOnly(anchor.drawAt), day, 1
	if start.After(end) {
		start, end, sign = end, start, -1
	}
	year, sequence, width, err := parseIssueParts(anchor.issue)
	if err != nil {
		return "", err
	}
	for date := start.AddDate(0, 0, 1); !date.After(end); date = date.AddDate(0, 0, 1) {
		if _, ok := schedule.weekdays[date.Weekday()]; ok {
			sequence += sign
		}
	}
	return formatIssue(year, sequence, width), nil
}
