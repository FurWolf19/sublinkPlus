package models

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"sublink/database"
	"sublink/payment/epayv2"

	"gorm.io/gorm"
)

// 订单状态与来源常量。
const (
	OrderStatusPending = "pending"
	OrderStatusPaid    = "paid"
	OrderStatusClosed  = "closed"

	OrderProviderEpay = "epay"

	OrderSourcePublic       = "public"
	OrderSourceAdminRenewal = "admin_renewal"
	OrderSourceAdminManual  = "admin_manual"

	// OrderReturnTokenBytes 是返回票据的随机字节数。
	OrderReturnTokenBytes = 32
)

// 订单层可判别错误。
var (
	ErrPendingOrderExists  = errors.New("subscription order: 该分享已有待支付订单")
	ErrOrderStateConflict  = errors.New("subscription order: 当前状态不允许该操作")
	ErrOrderBillingInvalid = errors.New("subscription order: 分享计费配置无效")
	ErrInvalidOrderSource  = errors.New("subscription order: 订单来源无效")
)

// SubscriptionOrder 是订阅付费订单。
//
// 订单创建时把分享的价格与时长复制成快照，后续分享改价不影响已创建订单。
// 金额单位为分，时长为秒。
type SubscriptionOrder struct {
	ID              int        `gorm:"primaryKey" json:"id"`
	ShareID         int        `gorm:"not null;index;index:idx_subscription_orders_share_status,priority:1" json:"share_id"`
	OutTradeNo      string     `gorm:"size:64;not null;uniqueIndex" json:"out_trade_no"`
	Provider        string     `gorm:"size:32;not null;default:'epay'" json:"provider"`
	Status          string     `gorm:"size:16;not null;default:'pending';index;index:idx_subscription_orders_share_status,priority:2" json:"status"`
	AmountCents     int64      `gorm:"not null;default:0" json:"amount_cents"`
	DurationSeconds int64      `gorm:"not null;default:0" json:"duration_seconds"`
	TradeNo         string     `gorm:"size:128;not null;default:''" json:"trade_no"`
	PaidAt          *time.Time `json:"paid_at"`
	ExpiresAt       *time.Time `json:"expires_at"`  // 本订单覆盖的会员到期时间（PaidAt + DurationSeconds）
	CheckoutAt      *time.Time `json:"checkout_at"` // 发起收银台的时间，由调用方写入
	ReturnTokenHash string     `gorm:"size:64;not null;default:''" json:"-"`
	Source          string     `gorm:"size:32;not null;default:'public'" json:"source"`
	AdminID         int        `gorm:"not null;default:0" json:"admin_id"`
	Note            string     `gorm:"size:255;not null;default:''" json:"note"`
	CreatedAt       time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"autoUpdateTime" json:"updated_at"`
}

func isValidOrderSource(source string) bool {
	switch source {
	case OrderSourcePublic, OrderSourceAdminRenewal, OrderSourceAdminManual:
		return true
	default:
		return false
	}
}

// GenerateOrderReturnToken 生成返回票据及其 SHA-256 哈希。
// 明文只返回给调用方一次，落库的是哈希。
func GenerateOrderReturnToken() (string, string, error) {
	return generateOrderReturnToken(rand.Reader)
}

func generateOrderReturnToken(random io.Reader) (string, string, error) {
	if random == nil {
		return "", "", fmt.Errorf("subscription order: 随机源不能为空")
	}

	buffer := make([]byte, OrderReturnTokenBytes)
	if _, err := io.ReadFull(random, buffer); err != nil {
		return "", "", fmt.Errorf("subscription order: 读取返回票据随机源失败: %w", err)
	}

	token := base64.RawURLEncoding.EncodeToString(buffer)
	return token, HashOrderReturnToken(token), nil
}

// HashOrderReturnToken 计算返回票据的 SHA-256 十六进制哈希。
func HashOrderReturnToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// VerifyReturnToken 校验明文票据是否匹配订单里保存的哈希。
func (o *SubscriptionOrder) VerifyReturnToken(token string) bool {
	if o == nil || o.ReturnTokenHash == "" || token == "" {
		return false
	}

	expected := HashOrderReturnToken(token)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(o.ReturnTokenHash)) == 1
}

// CreateSubscriptionOrder 为付费分享创建待支付订单，并返回一次性明文返回票据。
//
// 同一分享只允许一个 pending 订单：事务内对分享行加锁后复查，再插入订单。
// 金额与时长在该事务里从锁定后的分享行读取，避免使用调用方的过期快照。
func CreateSubscriptionOrder(share *SubscriptionShare, source string, adminID int) (*SubscriptionOrder, string, error) {
	if share == nil || share.ID <= 0 {
		return nil, "", fmt.Errorf("subscription order: 分享不存在")
	}
	source = strings.TrimSpace(source)
	if !isValidOrderSource(source) {
		return nil, "", fmt.Errorf("%w: %q", ErrInvalidOrderSource, source)
	}

	outTradeNo, err := epayv2.NewOutTradeNo()
	if err != nil {
		return nil, "", fmt.Errorf("subscription order: 生成订单号失败: %w", err)
	}
	returnToken, returnTokenHash, err := GenerateOrderReturnToken()
	if err != nil {
		return nil, "", err
	}

	order := &SubscriptionOrder{
		ShareID:         share.ID,
		OutTradeNo:      outTradeNo,
		Provider:        OrderProviderEpay,
		Status:          OrderStatusPending,
		ReturnTokenHash: returnTokenHash,
		Source:          source,
		AdminID:         adminID,
	}

	err = database.DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockShare(tx, share.ID)
		if err != nil {
			return err
		}
		if current.BillingMode != BillingModePaid || current.PriceCents < 1 || current.DurationSeconds < 1 {
			return fmt.Errorf("%w: share_id=%d", ErrOrderBillingInvalid, share.ID)
		}

		var pending int64
		if err := tx.Model(&SubscriptionOrder{}).
			Where("share_id = ? AND status = ?", share.ID, OrderStatusPending).
			Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return ErrPendingOrderExists
		}

		order.AmountCents = current.PriceCents
		order.DurationSeconds = current.DurationSeconds
		return tx.Create(order).Error
	})
	if err != nil {
		return nil, "", err
	}

	return order, returnToken, nil
}

// GetSubscriptionOrderByID 按主键查询订单。
func GetSubscriptionOrderByID(id int) (*SubscriptionOrder, error) {
	if id <= 0 {
		return nil, gorm.ErrRecordNotFound
	}

	var order SubscriptionOrder
	if err := database.DB.First(&order, id).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// GetSubscriptionOrderByOutTradeNo 按商户订单号查询订单。
func GetSubscriptionOrderByOutTradeNo(outTradeNo string) (*SubscriptionOrder, error) {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return nil, gorm.ErrRecordNotFound
	}

	var order SubscriptionOrder
	if err := database.DB.Where("out_trade_no = ?", outTradeNo).First(&order).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// GetPendingSubscriptionOrderByShareID 查询分享当前的待支付订单。
func GetPendingSubscriptionOrderByShareID(shareID int) (*SubscriptionOrder, error) {
	if shareID <= 0 {
		return nil, gorm.ErrRecordNotFound
	}

	var order SubscriptionOrder
	if err := database.DB.
		Where("share_id = ? AND status = ?", shareID, OrderStatusPending).
		First(&order).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// MarkPaid 把待支付订单转为已支付，并记录网关交易号与到期时间。
func (o *SubscriptionOrder) MarkPaid(tradeNo string, paidAt time.Time) error {
	if o == nil || o.ID <= 0 {
		return gorm.ErrRecordNotFound
	}
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return fmt.Errorf("subscription order: trade_no 不能为空")
	}
	if o.DurationSeconds < 1 {
		return fmt.Errorf("%w: duration_seconds=%d", ErrOrderBillingInvalid, o.DurationSeconds)
	}

	paid := paidAt.UTC()
	if paidAt.IsZero() {
		paid = time.Now().UTC()
	}
	expiresAt := paid.Add(time.Duration(o.DurationSeconds) * time.Second)

	result := database.DB.Model(&SubscriptionOrder{}).
		Where("id = ? AND status = ?", o.ID, OrderStatusPending).
		Updates(map[string]any{
			"status":     OrderStatusPaid,
			"trade_no":   tradeNo,
			"paid_at":    paid,
			"expires_at": expiresAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrOrderStateConflict
	}

	o.Status = OrderStatusPaid
	o.TradeNo = tradeNo
	o.PaidAt = &paid
	o.ExpiresAt = &expiresAt
	return nil
}

// Close 关闭待支付订单。只有 pending 状态可以关闭。
func (o *SubscriptionOrder) Close() error {
	if o == nil || o.ID <= 0 {
		return gorm.ErrRecordNotFound
	}

	result := database.DB.Model(&SubscriptionOrder{}).
		Where("id = ? AND status = ?", o.ID, OrderStatusPending).
		Update("status", OrderStatusClosed)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrOrderStateConflict
	}

	o.Status = OrderStatusClosed
	return nil
}
