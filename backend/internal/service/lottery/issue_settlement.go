package lottery

import (
	"errors"
	"fmt"
	"maps"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SettlementRequest struct {
	CorrectedIssue string     `json:"correctedIssue,omitempty"`
	Source         string     `json:"source" enums:"official,jisuapi"`
	CheckedAt      *time.Time `json:"checkedAt,omitempty"`
	TicketID       *uuid.UUID `json:"ticketId,omitempty"`
}

type SettlementResult struct {
	Draw                DrawHistoryItem `json:"draw"`
	Ticket              *TicketDetail   `json:"ticket,omitempty"`
	TicketCount         int             `json:"ticketCount"`
	RecommendationCount int             `json:"recommendationCount"`
}

type SettlementInfo struct {
	CheckedAt   time.Time `json:"checkedAt"`
	RedNumbers  string    `json:"redNumbers"`
	BlueNumbers string    `json:"blueNumbers"`
	Changed     bool      `json:"changed"`
}

func settlementInfo(saved, latest *model.OfficialDraw) *SettlementInfo {
	if saved == nil {
		return nil
	}
	changed := latest != nil && (saved.RedNumbers != latest.RedNumbers || saved.BlueNumbers != latest.BlueNumbers || !maps.Equal(saved.Prizes, latest.Prizes))
	return &SettlementInfo{CheckedAt: saved.CheckedAt, RedNumbers: saved.RedNumbers, BlueNumbers: saved.BlueNumbers, Changed: changed}
}

func selectedOfficial(tx *gorm.DB, userID *uuid.UUID, code, issue string) (*model.OfficialDraw, error) {
	if userID == nil {
		return nil, nil
	}
	var saved model.IssueSettlement
	result := tx.Where("user_id = ? AND lottery_code = ? AND issue = ?", *userID, code, normalizeIssueByCode(code, issue)).Limit(1).Find(&saved)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &saved.Official, nil
}

// 开奖列表一次读取本页的账号选择，不把个人结算来源写进共享的开奖记录。
func attachSettlements(userID string, items []DrawHistoryItem) error {
	if len(items) == 0 || userID == "" {
		return nil
	}
	issues := make([]string, 0, len(items))
	for _, item := range items {
		issues = append(issues, normalizeIssueByCode(item.LotteryCode, item.Issue))
	}
	var saved []model.IssueSettlement
	if err := db.DB.Where("user_id = ? AND issue IN ?", userID, issues).Find(&saved).Error; err != nil {
		return err
	}
	for index := range items {
		item := &items[index]
		for _, choice := range saved {
			if item.LotteryCode == choice.LotteryCode && normalizeIssueByCode(item.LotteryCode, item.Issue) == choice.Issue {
				item.Settlement = settlementInfo(&choice.Official, item.Official)
				break
			}
		}
	}
	return nil
}

func AttachSettlement(userID string, item *DrawHistoryItem) error {
	if item == nil {
		return nil
	}
	id, err := parseRequiredUserID(userID)
	if err != nil {
		return err
	}
	selected, err := selectedOfficial(db.DB, &id, item.LotteryCode, item.Issue)
	if err != nil {
		return err
	}
	item.Settlement = settlementInfo(selected, item.Official)
	return attachSingleOutcome(db.DB, userID, item)
}

var ErrSettlementConflict = errors.New("无法切换结算来源")
var errMissingBonus = fmt.Errorf("%w，命中奖级或追加奖金尚未公布，请稍后核对", ErrSettlementConflict)

func lockedDraw(tx *gorm.DB, id uuid.UUID) (model.DrawResult, error) {
	var draw model.DrawResult
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("PrizeDetails").First(&draw, "id = ?", id).Error
	return draw, err
}

// 单张票据的试算只附加在当前核对响应中，不写入共享开奖行。
func AttachTicketPreview(userID string, ticketID uuid.UUID, draw *DrawHistoryItem) error {
	owner, err := parseRequiredUserID(userID)
	if err != nil {
		return err
	}
	var ticket model.Ticket
	if err := db.DB.Preload("Entries").Where("id = ? AND user_id = ? AND lottery_code = ? AND issue IN ?", ticketID, owner, draw.LotteryCode, issueAliases(draw.LotteryCode, draw.Issue)).First(&ticket).Error; err != nil {
		return err
	}
	if draw.Official != nil && !draw.Official.RefreshFailed && draw.Official.CorrectedIssue == "" {
		draw.OfficialTicket = compareTicket(ticket, draw.Official, draw.jisu)
		if len(draw.Official.SupplementedPrizes) > 0 {
			draw.VerifiedTicket, err = buildTicketDetail(db.DB, ticket)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// 只接受来源、已确认的期号和公告时间，所有号码与奖金额均取自服务端。
func SetIssueSettlement(userID string, drawID uuid.UUID, request SettlementRequest) (*SettlementResult, error) {
	owner, err := parseRequiredUserID(userID)
	if err != nil {
		return nil, err
	}
	result := &SettlementResult{}
	err = db.DB.Transaction(func(tx *gorm.DB) error {
		draw, err := lockedDraw(tx, drawID)
		if err != nil {
			return err
		}
		if request.Source == "official" && (request.CorrectedIssue != "" || (draw.Official != nil && draw.Official.CorrectedIssue != "")) {
			draw, err = applyIssueProposal(tx, owner, draw, request)
			if err != nil {
				return err
			}
		}
		code := draw.LotteryCode
		issue := normalizeIssueByCode(code, draw.Issue)
		selected, err := saveSettlement(tx, owner, draw, request)
		if err != nil {
			return err
		}
		scope := func(q *gorm.DB) *gorm.DB {
			return q.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ? AND lottery_code = ? AND issue IN ?", owner, code, issueAliases(code, issue))
		}
		var tickets []model.Ticket
		if err := tx.Scopes(scope).Preload("Entries").Find(&tickets).Error; err != nil {
			return err
		}
		var recommendations []model.Recommendation
		if err := tx.Scopes(scope).Preload("Entries").Find(&recommendations).Error; err != nil {
			return err
		}
		judge := newSettlementJudge(draw, selected)
		found := request.TicketID == nil
		for _, ticket := range tickets {
			if request.TicketID != nil && ticket.Id == *request.TicketID {
				found = true
			}
			if err := settleTicket(tx, ticket, judge); err != nil {
				return err
			}
		}
		if !found {
			return gorm.ErrRecordNotFound
		}
		for _, recommendation := range recommendations {
			if err := settleRecommendation(tx, recommendation, judge); err != nil {
				return err
			}
		}
		result.TicketCount = len(tickets)
		result.RecommendationCount = len(recommendations)
		result.Draw = buildDrawHistoryItem(draw)
		result.Draw.Settlement = settlementInfo(selected, draw.Official)
		if err := attachSingleOutcome(tx, userID, &result.Draw); err != nil {
			return err
		}
		if request.TicketID != nil {
			result.Ticket, err = getTicketDetailWithDB(tx, request.TicketID.String(), userID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func saveSettlement(tx *gorm.DB, owner uuid.UUID, draw model.DrawResult, request SettlementRequest) (*model.OfficialDraw, error) {
	code := draw.LotteryCode
	issue := normalizeIssueByCode(code, draw.Issue)

	switch request.Source {
	case "official":
		selected := draw.Official
		if selected == nil || selected.CorrectedIssue != "" || selected.RefreshFailed || request.CheckedAt == nil || !selected.CheckedAt.Equal(*request.CheckedAt) {
			return nil, fmt.Errorf("%w，公告已更新或不可用，请重新核对后确认", ErrSettlementConflict)
		}
		if code != "ssq" && (code != "dlt" || issue < "2019019") {
			return nil, fmt.Errorf("%w，该期暂不支持官方结算", ErrSettlementConflict)
		}
		if len(selected.Prizes) == 0 {
			return nil, errMissingBonus
		}
		choice := model.IssueSettlement{UserID: owner, LotteryCode: code, Issue: issue, Official: *selected}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "lottery_code"}, {Name: "issue"}},
			DoUpdates: clause.AssignmentColumns([]string{"official"}),
		}).Create(&choice).Error; err != nil {
			return nil, err
		}
		return selected, nil
	case "jisuapi":
		if err := tx.Where("user_id = ? AND lottery_code = ? AND issue = ?", owner, code, issue).Delete(&model.IssueSettlement{}).Error; err != nil {
			return nil, err
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("%w，来源无效", ErrSettlementConflict)
	}
}

type settlementJudge func(reds, blues string, additional bool) (PrizeResult, error)

func newSettlementJudge(draw model.DrawResult, selected *model.OfficialDraw) settlementJudge {
	if selected == nil && draw.VerificationStatus == verificationMatched && draw.Official != nil && len(draw.Official.SupplementedPrizes) > 0 && !draw.Official.RefreshFailed {
		selected = draw.Official
	}
	if selected != nil {
		return func(reds, blues string, additional bool) (PrizeResult, error) {
			result, known := judgeOfficial(draw.LotteryCode, draw.Issue, reds, blues, additional, selected)
			if !known {
				return PrizeResult{}, errMissingBonus
			}
			return result, nil
		}
	}
	prizes := make(map[string]float64, len(draw.PrizeDetails))
	for _, prize := range draw.PrizeDetails {
		prizes[normalizePrizeName(prize.PrizeName)] = prize.SingleBonus
	}
	return func(reds, blues string, additional bool) (PrizeResult, error) {
		return JudgeNumbers(draw.LotteryCode, reds, blues, additional, draw, prizes), nil
	}
}
