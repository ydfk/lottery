package lottery

import (
	"context"
	"errors"
	"fmt"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ScanTicketInput struct {
	UserID      string
	Code        string
	Issue       string
	ImagePath   string
	OCRText     string
	PurchasedAt time.Time
	Notes       string
}

type TicketDetail struct {
	DrawID              string              `json:"drawId,omitempty"`
	Settlement          *SettlementInfo     `json:"settlement,omitempty"`
	VerificationMessage string              `json:"verificationMessage,omitempty"`
	VerificationStatus  string              `json:"verificationStatus,omitempty"`
	Official            *model.OfficialDraw `json:"official,omitempty"`
	OfficialTicket      *OfficialTicket     `json:"officialTicket,omitempty"`
	model.Ticket
	ImageURL        string                      `json:"imageUrl"`
	DrawDate        *time.Time                  `json:"drawDate"`
	DrawRedNumbers  string                      `json:"drawRedNumbers"`
	DrawBlueNumbers string                      `json:"drawBlueNumbers"`
	Recommendation  *TicketRecommendationDetail `json:"recommendation,omitempty"`
}

type TicketRecommendationDetail struct {
	ID        string                      `json:"id"`
	Issue     string                      `json:"issue"`
	DrawDate  *time.Time                  `json:"drawDate,omitempty"`
	Summary   string                      `json:"summary"`
	Entries   []TicketRecommendationEntry `json:"entries"`
	CreatedAt time.Time                   `json:"createdAt"`
}

type TicketRecommendationEntry struct {
	ID          string  `json:"id"`
	Sequence    int     `json:"sequence"`
	RedNumbers  string  `json:"redNumbers"`
	BlueNumbers string  `json:"blueNumbers"`
	PrizeAmount float64 `json:"prizeAmount"`
	PrizeName   string  `json:"prizeName"`
}

type TicketQueryOptions struct {
	MismatchOnly bool
	UserID       string
	Page         int
	PageSize     int
	LotteryCode  string
	Status       string
	Sort         string
}

type TicketPageResult struct {
	Items    []TicketDetail `json:"items"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
	Total    int64          `json:"total"`
	HasMore  bool           `json:"hasMore"`
}

func ScanTicket(ctx context.Context, input ScanTicketInput) (*TicketDetail, error) {
	upload, err := UploadTicketImage(UploadTicketImageInput{
		UserID:           input.UserID,
		Code:             input.Code,
		ImagePath:        input.ImagePath,
		OriginalFilename: "",
	})
	if err != nil {
		return nil, err
	}

	recognized, err := RecognizeUploadedTicket(ctx, RecognizeUploadedTicketInput{
		UserID:   input.UserID,
		Code:     input.Code,
		UploadID: upload.Id.String(),
		OCRText:  input.OCRText,
	})
	if err != nil {
		return nil, err
	}

	return CreateTicket(ctx, CreateTicketInput{
		UserID:      input.UserID,
		Code:        input.Code,
		UploadID:    upload.Id.String(),
		Issue:       resolveValue(input.Issue, recognized.Issue),
		PurchasedAt: input.PurchasedAt,
		Notes:       input.Notes,
	})
}

func recognizeTicket(ctx context.Context, code string, imagePath string, ocrText string) (*RecognitionResult, error) {
	if ocrText != "" {
		if code != "" {
			return ParseLotteryText(code, ocrText)
		}
		return DetectLotteryByText(ocrText)
	}

	var lotteryType *model.LotteryType
	provider := config.Current.Vision.Provider
	if code != "" {
		typeRecord, err := getLotteryType(code)
		if err != nil {
			return nil, err
		}
		lotteryType = &typeRecord
		provider = resolveValue(config.Current.Vision.Provider, typeRecord.VisionProvider)
	}

	recognizer := newVisionRecognizer(provider)
	if recognizer == nil {
		return nil, fmt.Errorf("未配置视觉模型，请填写 OCR 文本作为降级输入")
	}

	recognized, err := recognizer.Recognize(ctx, lotteryType, imagePath)
	if err != nil {
		return nil, err
	}
	if len(recognized.Entries) == 0 && recognized.RawText != "" {
		if code != "" {
			return ParseLotteryText(code, recognized.RawText)
		}
		return DetectLotteryByText(recognized.RawText)
	}
	if len(recognized.Entries) == 0 {
		return nil, fmt.Errorf("未从图片中识别到有效号码")
	}
	if recognized.LotteryCode == "" && code != "" {
		recognized.LotteryCode = code
	}
	return recognized, nil
}

func EvaluatePendingTickets(code string) error {
	tickets := make([]model.Ticket, 0)
	if err := db.DB.Where("lottery_code = ? AND status = ?", code, TicketStatusPending).Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		if err := EvaluateTicket(ticket.Id.String()); err != nil {
			return err
		}
	}
	return nil
}

func EvaluateTicketsByIssue(code string, issue string) error {
	tickets := make([]model.Ticket, 0)
	if err := db.DB.Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		if err := EvaluateTicket(ticket.Id.String()); err != nil {
			return err
		}
	}
	return nil
}

func EvaluateTicket(ticketID string) error {
	ticket := model.Ticket{}
	if err := db.DB.Preload("Entries").First(&ticket, "id = ?", ticketID).Error; err != nil {
		return err
	}
	if len(ticket.Entries) == 0 {
		return nil
	}

	canonicalIssue := normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)
	if canonicalIssue != "" && canonicalIssue != ticket.Issue {
		ticket.Issue = canonicalIssue
		if err := db.DB.Omit("Entries").Save(&ticket).Error; err != nil {
			return err
		}
	}

	draw, err := findSettlementDraw(ticket.LotteryCode, ticket.Issue)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if shouldDeferSettlement(ticket.LotteryCode, ticket.ManualDrawDate) {
			return resetTicketPending(ticket.Id.String())
		}
		if _, syncErr := SyncLatestDraw(context.Background(), ticket.LotteryCode, ticket.Issue); syncErr != nil {
			return nil
		}
		draw, err = findSettlementDraw(ticket.LotteryCode, ticket.Issue)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
	}
	if err != nil {
		return err
	}

	return db.DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockedDraw(tx, draw.Id)
		if err != nil {
			return err
		}
		// 等待本期结算锁期间票据可能已编辑，重新读取最新号码和所属期号。
		var latest model.Ticket
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Entries").First(&latest, "id = ?", ticket.Id).Error; err != nil {
			return err
		}
		if latest.LotteryCode != current.LotteryCode || normalizeIssueByCode(latest.LotteryCode, latest.Issue) != normalizeIssueByCode(current.LotteryCode, current.Issue) {
			return fmt.Errorf("票据期号已更新，请重新判奖")
		}
		selected, err := selectedOfficial(tx, latest.UserID, current.LotteryCode, current.Issue)
		if err != nil {
			return err
		}
		err = settleTicket(tx, latest, newSettlementJudge(current, selected))
		if errors.Is(err, errMissingBonus) {
			// 后续补录的票据可能命中当时还没有公布金额的奖级，保留待开奖状态。
			return resetTicketPendingWithDB(tx, ticket.Id.String())
		}
		return err
	})
}

func settleTicket(tx *gorm.DB, ticket model.Ticket, judge settlementJudge) error {
	if len(ticket.Entries) == 0 {
		return nil
	}
	totalPrize := 0.0
	hasWinning := false
	for _, entry := range ticket.Entries {
		result, err := judge(entry.RedNumbers, entry.BlueNumbers, entry.IsAdditional)
		if err != nil {
			return err
		}
		entry.IsWinning = result.IsWinning
		entry.PrizeName = result.PrizeName
		entry.PrizeAmount = result.PrizeAmount * float64(max(1, entry.Multiple))
		entry.MatchSummary = result.MatchSummary
		totalPrize += entry.PrizeAmount
		hasWinning = hasWinning || result.IsWinning
		if err := tx.Model(&entry).Select("IsWinning", "PrizeName", "PrizeAmount", "MatchSummary").Updates(&entry).Error; err != nil {
			return err
		}
	}

	checkedAt := time.Now()
	ticket.CheckedAt = &checkedAt
	ticket.PrizeAmount = totalPrize
	if hasWinning {
		ticket.Status = TicketStatusWon
	} else {
		ticket.Status = TicketStatusNotWon
	}
	return tx.Model(&ticket).Select("CheckedAt", "PrizeAmount", "Status").Updates(&ticket).Error
}

func RecheckTicket(ctx context.Context, ticketID string, code string, userID string) (*TicketDetail, error) {
	ticket := model.Ticket{}
	query := currentUserScope(db.DB.Preload("Entries"), userID)
	if code != "" {
		query = query.Where("lottery_code = ?", code)
	}
	if err := query.First(&ticket, "id = ?", ticketID).Error; err != nil {
		return nil, err
	}

	ticketIssue := normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)
	if ticketIssue == "" {
		return nil, fmt.Errorf("票据期号不能为空")
	}
	if _, err := findSettlementDraw(ticket.LotteryCode, ticketIssue); errors.Is(err, gorm.ErrRecordNotFound) {
		if shouldDeferSettlement(ticket.LotteryCode, ticket.ManualDrawDate) {
			if resetErr := resetTicketPending(ticket.Id.String()); resetErr != nil {
				return nil, resetErr
			}
			return GetTicketDetail(ticket.Id.String(), userID)
		}
		if _, syncErr := SyncLatestDraw(ctx, ticket.LotteryCode, ticketIssue); syncErr != nil {
			return nil, syncErr
		}
	} else if err != nil {
		return nil, err
	}
	if err := EvaluateTicket(ticket.Id.String()); err != nil {
		return nil, err
	}
	return GetTicketDetail(ticket.Id.String(), userID)
}

func GetTicketDetail(ticketID string, userID string) (*TicketDetail, error) {
	return getTicketDetailWithDB(db.DB, ticketID, userID)
}

func getTicketDetailWithDB(tx *gorm.DB, ticketID, userID string) (*TicketDetail, error) {
	ticket := model.Ticket{}
	if err := currentUserScope(tx.Preload("Entries"), userID).First(&ticket, "id = ?", ticketID).Error; err != nil {
		return nil, err
	}
	return buildTicketDetail(tx, ticket)
}

func buildTicketDetails(tickets []model.Ticket) ([]TicketDetail, error) {
	result := make([]TicketDetail, 0, len(tickets))
	for _, ticket := range tickets {
		detail, err := buildTicketDetail(db.DB, ticket)
		if err != nil {
			return nil, err
		}
		result = append(result, *detail)
	}
	return result, nil
}

func ListTickets(code string, limit int, userID string) ([]TicketDetail, error) {
	if limit <= 0 {
		limit = 20
	}

	tickets := make([]model.Ticket, 0)
	if err := currentUserScope(db.DB.Preload("Entries"), userID).Where("lottery_code = ?", code).Order("created_at desc").Limit(limit).Find(&tickets).Error; err != nil {
		return nil, err
	}

	return buildTicketDetails(tickets)
}

func ListAllTickets(limit int, userID string) ([]TicketDetail, error) {
	if limit <= 0 {
		limit = 20
	}

	tickets := make([]model.Ticket, 0)
	if err := currentUserScope(db.DB.Preload("Entries"), userID).Order("created_at desc").Limit(limit).Find(&tickets).Error; err != nil {
		return nil, err
	}

	return buildTicketDetails(tickets)
}

func QueryAllTickets(options TicketQueryOptions) (*TicketPageResult, error) {
	page := max(1, options.Page)
	pageSize := options.PageSize
	if pageSize <= 0 {
		pageSize = 10
	}
	if pageSize > 50 {
		pageSize = 50
	}

	query := currentUserScope(db.DB.Model(&model.Ticket{}), options.UserID).Scopes(applyTicketFilters(options))
	if options.MismatchOnly {
		matches, err := findHistoryMismatches(options)
		if err != nil {
			return nil, err
		}
		query = query.Where("id IN ?", matches.ticketIDs)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}
	tickets := make([]model.Ticket, 0)
	if err := query.Preload("Entries").Scopes(applyTicketSort(options.Sort)).
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&tickets).Error; err != nil {
		return nil, err
	}

	items, err := buildTicketDetails(tickets)
	if err != nil {
		return nil, err
	}

	return &TicketPageResult{
		Items:    items,
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		HasMore:  int64(page*pageSize) < total,
	}, nil
}

func applyTicketFilters(options TicketQueryOptions) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		if options.LotteryCode != "" {
			query = query.Where("lottery_code = ?", options.LotteryCode)
		}
		if options.Status != "" {
			query = query.Where("status = ?", options.Status)
		}
		return query
	}
}

func applyTicketSort(sort string) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		switch sort {
		case "oldest":
			query = query.Order("purchased_at asc").Order("created_at asc")
		case "prize_high":
			query = query.Order("prize_amount desc").Order("purchased_at desc")
		case "cost_high":
			query = query.Order("cost_amount desc").Order("purchased_at desc")
		default:
			query = query.Order("purchased_at desc").Order("created_at desc")
		}
		return query.Order("id")
	}
}

func buildTicketDetail(tx *gorm.DB, ticket model.Ticket) (*TicketDetail, error) {
	detail := &TicketDetail{
		Ticket:   ticket,
		ImageURL: buildPublicImageURL(ticket.ImagePath),
	}

	if draw, err := findTicketDisplayDraw(tx, ticket.LotteryCode, ticket.Issue); err == nil {
		drawDate := draw.DrawDate
		if ticket.ManualDrawDate != nil && !ticket.ManualDrawDate.IsZero() {
			drawDate = *ticket.ManualDrawDate
		}
		detail.DrawDate = &drawDate
		detail.DrawID = draw.Id.String()
		detail.DrawRedNumbers = draw.RedNumbers
		detail.DrawBlueNumbers = draw.BlueNumbers
		detail.VerificationMessage = draw.VerificationMessage
		detail.VerificationStatus = draw.VerificationStatus
		detail.Official = draw.Official
		if draw.Official != nil && !draw.Official.RefreshFailed && draw.Official.CorrectedIssue == "" {
			detail.OfficialTicket = compareTicket(ticket, draw.Official, jisuSnapshot(*draw))
		}
		selected, err := selectedOfficial(tx, ticket.UserID, ticket.LotteryCode, ticket.Issue)
		if err != nil {
			return nil, err
		}
		if selected != nil {
			detail.Settlement = settlementInfo(selected, draw.Official)
			detail.DrawRedNumbers = selected.RedNumbers
			detail.DrawBlueNumbers = selected.BlueNumbers
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	} else if ticket.ManualDrawDate != nil {
		detail.DrawDate = ticket.ManualDrawDate
	}
	if ticket.RecommendationID != nil {
		recommendation := model.Recommendation{}
		query := tx.Preload("Entries").Where("id = ?", *ticket.RecommendationID)
		if ticket.UserID != nil {
			query = query.Where("user_id = ?", *ticket.UserID)
		}
		if err := query.First(&recommendation).Error; err == nil {
			detail.Recommendation = buildTicketRecommendationDetail(recommendation)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	return detail, nil
}

func findSettlementDraw(code string, issue string) (*model.DrawResult, error) {
	draws := make([]model.DrawResult, 0)
	if err := db.DB.Preload("PrizeDetails").
		Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).
		Order("created_at desc").
		Order("issue desc").
		Find(&draws).Error; err != nil {
		return nil, err
	}
	for _, draw := range draws {
		return &draw, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func findTicketDisplayDraw(tx *gorm.DB, code string, issue string) (*model.DrawResult, error) {
	draws := make([]model.DrawResult, 0)
	if err := tx.Preload("PrizeDetails").Select("id", "source", "issue", "draw_date", "red_numbers", "blue_numbers", "verification_status", "verification_message", "official").
		Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).
		Order("created_at desc").
		Order("issue desc").
		Find(&draws).Error; err != nil {
		return nil, err
	}
	for _, draw := range draws {
		return &draw, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func resetTicketsPendingByIssueWithDB(tx *gorm.DB, code string, issue string) error {
	tickets := make([]model.Ticket, 0)
	if err := tx.Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		if err := resetTicketPendingWithDB(tx, ticket.Id.String()); err != nil {
			return err
		}
	}
	return nil
}

func resetTicketPendingWithDB(tx *gorm.DB, ticketID string) error {
	if err := tx.Model(&model.TicketEntry{}).
		Where("ticket_id = ?", ticketID).
		Updates(map[string]any{
			"is_winning":    false,
			"prize_name":    "",
			"prize_amount":  0,
			"match_summary": "待开奖",
		}).Error; err != nil {
		return err
	}

	return tx.Model(&model.Ticket{}).
		Where("id = ?", ticketID).
		Updates(map[string]any{
			"status":       TicketStatusPending,
			"checked_at":   nil,
			"prize_amount": 0,
		}).Error
}

func resetTicketPending(ticketID string) error {
	return db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.TicketEntry{}).
			Where("ticket_id = ?", ticketID).
			Updates(map[string]any{
				"is_winning":    false,
				"prize_name":    "",
				"prize_amount":  0,
				"match_summary": "待开奖",
			}).Error; err != nil {
			return err
		}

		return tx.Model(&model.Ticket{}).
			Where("id = ?", ticketID).
			Updates(map[string]any{
				"status":       TicketStatusPending,
				"checked_at":   nil,
				"prize_amount": 0,
			}).Error
	})
}

func buildTicketRecommendationDetail(recommendation model.Recommendation) *TicketRecommendationDetail {
	entries := make([]TicketRecommendationEntry, 0, len(recommendation.Entries))
	for _, entry := range recommendation.Entries {
		entries = append(entries, TicketRecommendationEntry{
			ID:          entry.Id.String(),
			Sequence:    entry.Sequence,
			RedNumbers:  entry.RedNumbers,
			BlueNumbers: entry.BlueNumbers,
			PrizeAmount: entry.PrizeAmount,
			PrizeName:   entry.PrizeName,
		})
	}

	return &TicketRecommendationDetail{
		ID:        recommendation.Id.String(),
		Issue:     recommendation.Issue,
		DrawDate:  recommendation.DrawDate,
		Summary:   recommendation.Summary,
		Entries:   entries,
		CreatedAt: recommendation.CreatedAt,
	}
}
