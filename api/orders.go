package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"sublink/models"
	"sublink/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// orderListQuery 是后台订单列表的查询参数。
type orderListQuery struct {
	ShareID  int    `form:"share_id"`
	Status   string `form:"status"`
	Page     int    `form:"page"`
	PageSize int    `form:"page_size"`
}

// orderRenewRequest 是管理员创建续费订单的请求体。
//
// 金额与时长只作为该订单的快照，不改动分享的计费配置与订阅 token。
type orderRenewRequest struct {
	ShareID         int    `json:"share_id" binding:"required"`
	PriceCents      int64  `json:"price_cents" binding:"required"`
	DurationSeconds int64  `json:"duration_seconds" binding:"required"`
	Note            string `json:"note"`
}

// orderMarkPaidRequest 是人工补单的请求体，备注必填。
type orderMarkPaidRequest struct {
	Note string `json:"note"`
}

// currentOperatorID 取当前登录用户的主键，用于订单的 admin_id 字段。
//
// 用户记录缺失不影响业务流程，只记录 0 并留日志：admin_id 是审计元数据，
// 不是权限判定依据（权限由 AuthToken 与 DemoModeRestrict 负责）。
func currentOperatorID(c *gin.Context) int {
	usernameValue, exists := c.Get("username")
	if !exists {
		return 0
	}
	username, ok := usernameValue.(string)
	if !ok || strings.TrimSpace(username) == "" {
		return 0
	}

	user := &models.User{Username: username}
	if err := user.Find(); err != nil {
		utils.Warn("查询订单操作人失败，admin_id 记 0: %v", err)
		return 0
	}
	return user.ID
}

// currentOperatorName 返回记录到订单 operator 字段的操作人标识。
// AuthToken 对 API Key 也会解析出用户名；找不到用户名时退回 api-key。
func currentOperatorName(c *gin.Context) string {
	if usernameValue, exists := c.Get("username"); exists {
		if username, ok := usernameValue.(string); ok && strings.TrimSpace(username) != "" {
			return strings.TrimSpace(username)
		}
	}
	if strings.TrimSpace(c.GetHeader("X-API-Key")) != "" {
		return "api-key"
	}
	return ""
}

// parseOrderID 解析路径中的订单主键，非法时直接回 400。
func parseOrderID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "无效的订单ID"})
		return 0, false
	}
	return id, true
}

// writeOrderError 把订单模型的错误映射成 HTTP 响应。
func writeOrderError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "msg": "订单不存在"})
	case errors.Is(err, models.ErrOrderStateConflict):
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "msg": "当前订单状态不允许该操作"})
	case errors.Is(err, models.ErrOrderBillingInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "计费参数无效: " + err.Error()})
	case errors.Is(err, models.ErrOrderNoteTooLong):
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "备注最多 255 字"})
	default:
		utils.Error("订单操作失败: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "msg": "订单操作失败"})
	}
}

func isKnownOrderStatus(status string) bool {
	switch status {
	case "", models.OrderStatusPending, models.OrderStatusPaid, models.OrderStatusClosed:
		return true
	default:
		return false
	}
}

// ListOrders 分页查询订单，支持按分享与状态过滤。
func ListOrders(c *gin.Context) {
	var query orderListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "参数错误: " + err.Error()})
		return
	}
	status := strings.TrimSpace(query.Status)
	if !isKnownOrderStatus(status) {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "无效的订单状态"})
		return
	}

	page := query.Page
	if page < 1 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	orders, total, err := models.ListSubscriptionOrders(models.SubscriptionOrderFilter{
		ShareID:  query.ShareID,
		Status:   status,
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		writeOrderError(c, err)
		return
	}

	utils.OkDetailed(c, "获取订单列表成功", gin.H{
		"list":      orders,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetOrder 返回单个订单详情。
func GetOrder(c *gin.Context) {
	id, ok := parseOrderID(c)
	if !ok {
		return
	}

	order, err := models.GetSubscriptionOrderByID(id)
	if err != nil {
		writeOrderError(c, err)
		return
	}
	utils.OkWithData(c, order)
}

// RenewOrder 创建管理员续费订单：关闭该分享旧的待支付订单，
// 再按请求的金额与时长建新订单。分享 token 保持不变。
func RenewOrder(c *gin.Context) {
	var req orderRenewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "参数错误: " + err.Error()})
		return
	}

	share, err := models.GetSubscriptionShareByID(req.ShareID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "msg": "分享不存在"})
			return
		}
		writeOrderError(c, err)
		return
	}
	if err := models.ValidateShareBilling(models.BillingModePaid, req.PriceCents, req.DurationSeconds); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "计费参数无效: " + err.Error()})
		return
	}

	order, err := models.CreateAdminRenewalOrder(share, req.PriceCents, req.DurationSeconds, req.Note, currentOperatorID(c))
	if err != nil {
		writeOrderError(c, err)
		return
	}

	utils.OkDetailed(c, "续费订单已创建", order)
}

// MarkOrderPaid 由管理员人工确认到账。
//
// 只允许待支付订单；确认后按确认时间延期 paid_until，并把订单来源标为
// admin_manual 同时记录操作人与备注。重复确认会被拒绝，且不会重复延期。
func MarkOrderPaid(c *gin.Context) {
	id, ok := parseOrderID(c)
	if !ok {
		return
	}

	var req orderMarkPaidRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "参数错误: " + err.Error()})
		return
	}
	note := strings.TrimSpace(req.Note)
	if note == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "备注 note 不能为空"})
		return
	}
	if len([]rune(note)) > 255 {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "msg": "备注最多 255 字"})
		return
	}

	order, err := models.GetSubscriptionOrderByID(id)
	if err != nil {
		writeOrderError(c, err)
		return
	}

	alreadyPaid, err := order.ConfirmPaidManually(currentOperatorID(c), currentOperatorName(c), note, time.Now())
	if err != nil {
		writeOrderError(c, err)
		return
	}
	if alreadyPaid {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "msg": "订单已支付，请勿重复确认"})
		return
	}

	utils.OkDetailed(c, "订单已标记为已支付", order)
}

// CloseOrder 关闭待支付订单。
func CloseOrder(c *gin.Context) {
	id, ok := parseOrderID(c)
	if !ok {
		return
	}

	order, err := models.GetSubscriptionOrderByID(id)
	if err != nil {
		writeOrderError(c, err)
		return
	}
	if err := order.Close(); err != nil {
		writeOrderError(c, err)
		return
	}

	utils.OkDetailed(c, "订单已关闭", order)
}
