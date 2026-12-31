package lottery

import (
	"errors"

	"go-fiber-starter/internal/api/response"
	lotteryService "go-fiber-starter/internal/service/lottery"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// @Summary 分页获取历史开奖记录
// @Description 返回系统已同步入库的历史开奖记录，支持按彩种、期号、开奖日期筛选，并按开奖时间排序
// @Tags lottery
// @Produce json
// @Security BearerAuth
// @Param page query int false "页码，默认 1"
// @Param pageSize query int false "每页数量，默认 20，最大 50"
// @Param lotteryCode query string false "彩票编码，如 ssq、dlt"
// @Param issue query string false "期号"
// @Param drawDate query string false "开奖日期，格式 2026-03-22"
// @Param verificationStatus query string false "核对状态" Enums(pending, matched, mismatch, partial, unavailable)
// @Param sort query string false "排序，可选 latest、oldest"
// @Success 200 {object} DrawPageResponse
// @Failure 500 {object} ErrorResponse
// @Router /lotteries/draws/history [get]
func ListDrawHistory(c *fiber.Ctx) error {
	userID, err := currentUserID(c)
	if err != nil {
		return err
	}

	options := drawQueryOptions(c)
	options.UserID = userID
	data, err := lotteryService.QueryDrawResults(options)
	if err != nil {
		return err
	}
	return response.Success(c, data)
}

func drawQueryOptions(c *fiber.Ctx) lotteryService.DrawQueryOptions {
	return lotteryService.DrawQueryOptions{
		VerificationStatus: c.Query("verificationStatus"),
		Page:               parseIntValue(c.Query("page"), 1),
		PageSize:           parseIntValue(c.Query("pageSize"), 20),
		LotteryCode:        c.Query("lotteryCode"),
		Issue:              c.Query("issue"),
		DrawDate:           c.Query("drawDate"),
		Sort:               c.Query("sort", "latest"),
	}
}

// @Summary 按历史开奖筛选条件生成核对批次
// @Tags lottery
// @Produce json
// @Security BearerAuth
// @Param lotteryCode query string false "彩种"
// @Param issue query string false "期号"
// @Param drawDate query string false "开奖日期"
// @Param verificationStatus query string false "核对状态" Enums(pending, matched, mismatch, partial, unavailable)
// @Param purchasedOnly query bool false "仅当前账号购买过的期次"
// @Param mismatchOnly query bool false "仅核对当前账号历史中存在差异的期次"
// @Param ticketStatus query string false "购买历史票据状态" Enums(pending, won, not_won)
// @Success 200 {object} VerificationPlanResponse
// @Router /lotteries/draws/verification-batches [get]
func PlanVerificationBatches(c *fiber.Ctx) error {
	userID, err := currentUserID(c)
	if err != nil {
		return err
	}
	options := drawQueryOptions(c)
	options.UserID = userID
	options.PurchasedOnly = c.QueryBool("purchasedOnly")
	options.TicketStatus = c.Query("ticketStatus")
	options.MismatchOnly = c.QueryBool("mismatchOnly")
	batches, err := lotteryService.PlanVerificationBatches(options)
	if err != nil {
		return err
	}
	return response.Success(c, batches)
}

// @Summary 批量核对同一彩种最多 30 期，汇总极速与官方的中奖和金额差异，单期并发更新时跳过
// @Tags lottery
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body lotteryService.VerificationBatch true "待核对记录 ID 和是否自动应用官方结果 applyOfficial"
// @Success 200 {object} VerificationBatchResponse
// @Failure 400 {object} ErrorResponse
// @Router /lotteries/draws/verify-batch [post]
func VerifyDrawBatch(c *fiber.Ctx) error {
	userID, err := currentUserID(c)
	if err != nil {
		return err
	}
	var batch lotteryService.VerificationBatch
	if err := c.BodyParser(&batch); err != nil {
		return response.Error(c, "无效的批量核对参数", fiber.StatusBadRequest)
	}
	counts, err := lotteryService.VerifyDrawBatch(c.Context(), batch, userID)
	if errors.Is(err, lotteryService.ErrInvalidVerificationBatch) {
		return response.Error(c, err.Error(), fiber.StatusBadRequest)
	}
	if err != nil {
		return err
	}
	return response.Success(c, counts)
}

// @Summary 核对官方开奖，安全补齐缺失的奖级并重算，不切换账号结算来源
// @Tags lottery
// @Produce json
// @Security BearerAuth
// @Param id path string true "开奖记录 ID"
// @Param ticketId query string false "历史票据 ID，用于复算当前账号的单票差异"
// @Success 200 {object} VerifiedDrawResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /lotteries/draws/{id}/verify [post]
func VerifyDraw(c *fiber.Ctx) error {
	userID, err := currentUserID(c)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.Error(c, "开奖记录 ID 无效", fiber.StatusBadRequest)
	}
	draw, err := lotteryService.VerifyDraw(c.Context(), id)
	if err != nil {
		return err
	}
	if ticketID := c.Query("ticketId"); ticketID != "" {
		id, err := uuid.Parse(ticketID)
		if err != nil {
			return response.Error(c, "票据 ID 无效", fiber.StatusBadRequest)
		}
		err = lotteryService.AttachTicketPreview(userID, id, draw)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.Error(c, "票据与开奖不匹配，请刷新后重试", fiber.StatusNotFound)
		}
		if err != nil {
			return err
		}
	}
	if err := lotteryService.AttachSettlement(userID, draw); err != nil {
		return err
	}
	return response.Success(c, draw)
}

// @Summary 切换当前账号本期结算来源并重算全部票据和推荐
// @Tags lottery
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "开奖记录 ID"
// @Param request body lotteryService.SettlementRequest true "采用官方时提交公告 checkedAt，错期时同时提交 correctedIssue，恢复接口使用 jisuapi"
// @Success 200 {object} SettlementResponse
// @Failure 400 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 409 {object} ErrorResponse
// @Router /lotteries/draws/{id}/settlement [post]
func SetIssueSettlement(c *fiber.Ctx) error {
	userID, err := currentUserID(c)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(c.Params("id"))
	var request lotteryService.SettlementRequest
	if err != nil || c.BodyParser(&request) != nil {
		return response.Error(c, "结算参数无效", fiber.StatusBadRequest)
	}
	result, err := lotteryService.SetIssueSettlement(userID, id, request)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return response.Error(c, "找不到对应的开奖记录或票据", fiber.StatusNotFound)
	}
	if errors.Is(err, lotteryService.ErrSettlementConflict) {
		return response.Error(c, err.Error(), fiber.StatusConflict)
	}
	if err != nil {
		return err
	}
	return response.Success(c, result)
}
