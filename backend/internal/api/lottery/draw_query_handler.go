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

	data, err := lotteryService.QueryDrawResults(lotteryService.DrawQueryOptions{
		UserID:             userID,
		VerificationStatus: c.Query("verificationStatus"),
		Page:               parseIntValue(c.Query("page"), 1),
		PageSize:           parseIntValue(c.Query("pageSize"), 20),
		LotteryCode:        c.Query("lotteryCode"),
		Issue:              c.Query("issue"),
		DrawDate:           c.Query("drawDate"),
		Sort:               c.Query("sort", "latest"),
	})
	if err != nil {
		return err
	}
	return response.Success(c, data)
}

// @Summary 单独从官方渠道核对已入库开奖，不修改票据结算
// @Tags lottery
// @Produce json
// @Security BearerAuth
// @Param id path string true "开奖记录 ID"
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
// @Param request body lotteryService.SettlementRequest true "采用官方时需提交当前公告 checkedAt，恢复接口时使用 jisuapi"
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
