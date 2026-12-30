package lottery

import (
	"time"

	"go-fiber-starter/internal/model/base"

	"github.com/google/uuid"
)

type OfficialPrize struct {
	WinnerCount int     `json:"winnerCount"`
	SingleBonus float64 `json:"singleBonus"`
}

type OfficialDraw struct {
	PrizeOnlyDifference bool     `json:"prizeOnlyDifference,omitempty"`
	SupplementedPrizes  []string `json:"supplementedPrizes,omitempty"`

	// 同日公告的期号与本地不同时仅作为更正候选，确认前不参与判奖。
	CorrectedIssue string                   `json:"correctedIssue,omitempty"`
	CorrectionDate string                   `json:"correctionDate,omitempty"`
	Source         string                   `json:"source"`
	CheckedAt      time.Time                `json:"checkedAt"`
	RedNumbers     string                   `json:"redNumbers"`
	BlueNumbers    string                   `json:"blueNumbers"`
	Prizes         map[string]OfficialPrize `json:"prizes"`
	Differences    []string                 `json:"differences"`
	RefreshFailed  bool                     `json:"refreshFailed"`
}

// 每个账号按彩种和规范期号保存自己确认的官方公告，后续同步不改写此快照。
type IssueSettlement struct {
	UserID      uuid.UUID    `gorm:"type:uuid;primaryKey"`
	LotteryCode string       `gorm:"size:32;primaryKey"`
	Issue       string       `gorm:"size:32;primaryKey"`
	Official    OfficialDraw `gorm:"serializer:json;type:text;not null"`
}

type DrawResult struct {
	VerificationMessage string        `gorm:"size:256" json:"verificationMessage,omitempty"`
	VerificationStatus  string        `gorm:"size:16;index" json:"verificationStatus,omitempty"`
	Official            *OfficialDraw `gorm:"serializer:json;type:text" json:"official,omitempty"`
	VerificationAttempt *time.Time    `json:"-"`
	base.BaseModel
	LotteryCode     string      `gorm:"uniqueIndex:idx_lottery_issue;size:32" json:"lotteryCode"`
	Issue           string      `gorm:"uniqueIndex:idx_lottery_issue;size:32" json:"issue"`
	DrawDate        time.Time   `json:"drawDate"`
	RedNumbers      string      `gorm:"size:64" json:"redNumbers"`
	BlueNumbers     string      `gorm:"size:32" json:"blueNumbers"`
	SaleAmount      float64     `json:"saleAmount"`
	PrizePoolAmount float64     `json:"prizePoolAmount"`
	Source          string      `gorm:"size:32" json:"source"`
	RawPayload      string      `gorm:"type:text" json:"rawPayload"`
	PrizeDetails    []DrawPrize `json:"prizeDetails"`
}

type DrawPrize struct {
	base.BaseModel
	DrawResultID uuid.UUID `gorm:"type:uuid;index" json:"drawResultId"`
	PrizeName    string    `gorm:"size:32" json:"prizeName"`
	PrizeRule    string    `gorm:"size:128" json:"prizeRule"`
	WinnerCount  int       `json:"winnerCount"`
	SingleBonus  float64   `json:"singleBonus"`
}

func (DrawResult) TableName() string {
	return "draw_results"
}

func (DrawPrize) TableName() string {
	return "draw_prizes"
}
