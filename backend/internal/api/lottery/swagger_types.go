package lottery

import (
	model "go-fiber-starter/internal/model/lottery"
	lotteryService "go-fiber-starter/internal/service/lottery"
)

type ErrorResponse struct {
	Flag bool   `json:"flag" example:"false"`
	Code int    `json:"code" example:"500"`
	Msg  string `json:"msg" example:"请求失败"`
	Time string `json:"time" example:"2026-03-16T10:00:00Z"`
}

type LotteryListResponse struct {
	Flag bool                `json:"flag" example:"true"`
	Code int                 `json:"code" example:"200"`
	Data []model.LotteryType `json:"data"`
	Time string              `json:"time" example:"2026-03-16T10:00:00Z"`
}

type DashboardResponse struct {
	Flag bool                         `json:"flag" example:"true"`
	Code int                          `json:"code" example:"200"`
	Data lotteryService.DashboardData `json:"data"`
	Time string                       `json:"time" example:"2026-03-16T10:00:00Z"`
}

type DashboardTrendResponse struct {
	Flag bool                          `json:"flag" example:"true"`
	Code int                           `json:"code" example:"200"`
	Data lotteryService.DashboardTrend `json:"data"`
	Time string                        `json:"time" example:"2026-03-16T10:00:00Z"`
}

type RecommendationResponse struct {
	Flag bool                 `json:"flag" example:"true"`
	Code int                  `json:"code" example:"200"`
	Data model.Recommendation `json:"data"`
	Time string               `json:"time" example:"2026-03-16T10:00:00Z"`
}

type RecommendationListResponse struct {
	Flag bool                                  `json:"flag" example:"true"`
	Code int                                   `json:"code" example:"200"`
	Data []lotteryService.RecommendationDetail `json:"data"`
	Time string                                `json:"time" example:"2026-03-16T10:00:00Z"`
}

type RecommendationPageResponse struct {
	Flag bool                                    `json:"flag" example:"true"`
	Code int                                     `json:"code" example:"200"`
	Data lotteryService.RecommendationPageResult `json:"data"`
	Time string                                  `json:"time" example:"2026-03-16T10:00:00Z"`
}

type RecommendationDetailResponse struct {
	Flag bool                                `json:"flag" example:"true"`
	Code int                                 `json:"code" example:"200"`
	Data lotteryService.RecommendationDetail `json:"data"`
	Time string                              `json:"time" example:"2026-03-16T10:00:00Z"`
}

type AIRequestLogPageResponse struct {
	Flag bool                            `json:"flag"`
	Code int                             `json:"code"`
	Data lotteryService.AIRequestLogPage `json:"data"`
	Time string                          `json:"time"`
}

type AIRequestLogDetailResponse struct {
	Flag bool               `json:"flag"`
	Code int                `json:"code"`
	Data model.AIRequestLog `json:"data"`
	Time string             `json:"time"`
}

type SyncResultResponse struct {
	Flag bool                      `json:"flag" example:"true"`
	Code int                       `json:"code" example:"200"`
	Data lotteryService.SyncResult `json:"data"`
	Time string                    `json:"time" example:"2026-03-16T10:00:00Z"`
}

type BatchSyncResultResponse struct {
	Flag bool                           `json:"flag" example:"true"`
	Code int                            `json:"code" example:"200"`
	Data lotteryService.BatchSyncResult `json:"data"`
	Time string                         `json:"time" example:"2026-03-16T10:00:00Z"`
}

type SettlementResponse struct {
	Flag bool                            `json:"flag"`
	Code int                             `json:"code"`
	Data lotteryService.SettlementResult `json:"data"`
	Time string                          `json:"time"`
}

type VerificationPlanResponse struct {
	Flag bool                               `json:"flag"`
	Code int                                `json:"code"`
	Data []lotteryService.VerificationBatch `json:"data"`
	Time string                             `json:"time"`
}

type VerificationBatchResponse struct {
	Flag bool                              `json:"flag"`
	Code int                               `json:"code"`
	Data lotteryService.VerificationCounts `json:"data"`
	Time string                            `json:"time"`
}

type VerifiedDrawResponse struct {
	Flag bool                           `json:"flag"`
	Code int                            `json:"code"`
	Data lotteryService.DrawHistoryItem `json:"data"`
	Time string                         `json:"time"`
}

type DrawPageResponse struct {
	Flag bool                          `json:"flag" example:"true"`
	Code int                           `json:"code" example:"200"`
	Data lotteryService.DrawPageResult `json:"data"`
	Time string                        `json:"time" example:"2026-03-16T10:00:00Z"`
}

type TicketListResponse struct {
	Flag bool                          `json:"flag" example:"true"`
	Code int                           `json:"code" example:"200"`
	Data []lotteryService.TicketDetail `json:"data"`
	Time string                        `json:"time" example:"2026-03-16T10:00:00Z"`
}

type TicketPageResponse struct {
	Flag bool                            `json:"flag" example:"true"`
	Code int                             `json:"code" example:"200"`
	Data lotteryService.TicketPageResult `json:"data"`
	Time string                          `json:"time" example:"2026-03-16T10:00:00Z"`
}

type TicketDetailResponse struct {
	Flag bool                        `json:"flag" example:"true"`
	Code int                         `json:"code" example:"201"`
	Data lotteryService.TicketDetail `json:"data"`
	Time string                      `json:"time" example:"2026-03-16T10:00:00Z"`
}

type TicketUploadResponse struct {
	Flag bool                              `json:"flag" example:"true"`
	Code int                               `json:"code" example:"201"`
	Data lotteryService.TicketUploadDetail `json:"data"`
	Time string                            `json:"time" example:"2026-03-16T10:00:00Z"`
}

type TicketRecognitionResponse struct {
	Flag bool                                  `json:"flag" example:"true"`
	Code int                                   `json:"code" example:"200"`
	Data lotteryService.TicketRecognitionDraft `json:"data"`
	Time string                                `json:"time" example:"2026-03-16T10:00:00Z"`
}

type TicketImportResponse struct {
	Flag bool                              `json:"flag" example:"true"`
	Code int                               `json:"code" example:"200"`
	Data lotteryService.TicketImportResult `json:"data"`
	Time string                            `json:"time" example:"2026-03-16T10:00:00Z"`
}

type DeleteResponse struct {
	Flag bool           `json:"flag" example:"true"`
	Code int            `json:"code" example:"200"`
	Data map[string]any `json:"data"`
	Time string         `json:"time" example:"2026-03-16T10:00:00Z"`
}
