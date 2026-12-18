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
	"regexp"
	"strings"
	"time"

	"sublink/database"
	"sublink/payment/epayv2"
	"sublink/utils"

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

const (
	// OrderTTL 是待支付订单的有效期。超过后不再复用，应重新建单。
	OrderTTL = 24 * time.Hour
)

// SQLite 的并发写会在拿不到锁时立即返回 SQLITE_BUSY/LOCKED，而不是等待
// busy timeout；确认支付因此允许有限次重试，让后到的通知看到已支付状态。
const (
	confirmPaidSQLiteAttempts = 5
	confirmPaidRetryDelay     = 5 * time.Millisecond
)

// 订单层可判别错误。
var (
	ErrPendingOrderExists      = errors.New("subscription order: 该分享已有待支付订单")
	ErrOrderStateConflict      = errors.New("subscription order: 当前状态不允许该操作")
	ErrOrderBillingInvalid     = errors.New("subscription order: 分享计费配置无效")
	ErrShareAlreadyPaid        = errors.New("subscription order: 分享仍在有效付费期内")
	ErrInvalidOrderSource      = errors.New("subscription order: 订单来源无效")
	ErrOrderNoteTooLong        = errors.New("subscription order: 备注最多 255 字")
	ErrOrderPaymentTypeInvalid = errors.New("subscription order: 支付方式无效")
)

// orderPaymentTypePattern 与 payment.Method 的渠道代码规则保持一致：
// 只允许字母、数字、下划线与连字符，长度 1–32。
var orderPaymentTypePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// SubscriptionOrder 是订阅付费订单。
//
// 订单创建时把分享的价格与时长复制成快照，后续分享改价不影响已创建订单。
// 金额单位为分，时长为秒。
type SubscriptionOrder struct {
	ID              int    `gorm:"primaryKey" json:"id"`
	ShareID         int    `gorm:"not null;index;index:idx_subscription_orders_share_status,priority:1" json:"share_id"`
	OutTradeNo      string `gorm:"size:64;not null;uniqueIndex" json:"out_trade_no"`
	Provider        string `gorm:"size:32;not null;default:'epay'" json:"provider"`
	Status          string `gorm:"size:16;not null;default:'pending';index;index:idx_subscription_orders_share_status,priority:2" json:"status"`
	AmountCents     int64  `gorm:"not null;default:0" json:"amount_cents"`
	DurationSeconds int64  `gorm:"not null;default:0" json:"duration_seconds"`
	TradeNo         string `gorm:"size:128;not null;default:''" json:"trade_no"`
	// PaymentType 是付款人在收银台选择的网关渠道代码；空字符串表示由网关决定。
	// 由 AutoMigrate 添加，旧订单读出为空。
	PaymentType     string     `gorm:"size:32;not null;default:''" json:"payment_type"`
	PaidAt          *time.Time `json:"paid_at"`
	ExpiresAt       *time.Time `json:"expires_at"`  // 本订单覆盖的会员到期时间（PaidAt + DurationSeconds）
	CheckoutAt      *time.Time `json:"checkout_at"` // 发起收银台的时间，由调用方写入
	ReturnTokenHash string     `gorm:"size:64;not null;default:''" json:"-"`
	// ReturnToken 是回跳票据明文。续付要复用同一张票据，服务端必须能读回来；
	// 哈希仍保留用于校验，明文不对外输出。
	ReturnToken string    `gorm:"size:64;not null;default:''" json:"-"`
	Source      string    `gorm:"size:32;not null;default:'public'" json:"source"`
	AdminID     int       `gorm:"not null;default:0" json:"admin_id"`
	Operator    string    `gorm:"size:64;not null;default:''" json:"operator"`
	Note        string    `gorm:"size:255;not null;default:''" json:"note"`
	CreatedAt   time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

func isValidOrderSource(source string) bool {
	switch source {
	case OrderSourcePublic, OrderSourceAdminRenewal, OrderSourceAdminManual:
		return true
	default:
		return false
	}
}

// GenerateOrderReturnToken 生成回跳票据及其 SHA-256 哈希。
// 明文用于拼回跳链接，创建订单时与哈希一起落库，续付直接复用。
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

// IsExpired 判断待支付订单是否已超过 OrderTTL。
// 只对 pending 有意义：已支付与已关闭订单不因 TTL 改变状态。
func (o *SubscriptionOrder) IsExpired(now time.Time) bool {
	if o == nil || o.Status != OrderStatusPending || o.CreatedAt.IsZero() {
		return false
	}
	return !now.Before(o.CreatedAt.Add(OrderTTL))
}

// IsCheckoutFresh 判断订单是否已进入收银台并等待支付结果。
// 确认中状态不设固定超时窗口，一直持续到订单按 OrderTTL 过期或关闭。
func (o *SubscriptionOrder) IsCheckoutFresh(now time.Time) bool {
	if o == nil || o.CheckoutAt == nil {
		return false
	}
	return true
}

// EnsureReturnToken 返回待支付订单当前可复用的回跳票据明文。
//
// 新订单创建时明文与哈希同时落库；续付直接复用同一张票据，不换发，
// 因此并发或先后续付拿到的都是同一张票据，用户手里的回跳链接在新结账前一直有效。
// 升级前创建、只存了哈希的订单在首次续付时补生成一次并落库。
func (o *SubscriptionOrder) EnsureReturnToken() (string, error) {
	if o == nil || o.ID <= 0 {
		return "", gorm.ErrRecordNotFound
	}

	current, err := GetSubscriptionOrderByID(o.ID)
	if err != nil {
		return "", err
	}
	if current.Status != OrderStatusPending {
		return "", ErrOrderStateConflict
	}
	if current.ReturnToken != "" {
		o.ReturnToken = current.ReturnToken
		o.ReturnTokenHash = current.ReturnTokenHash
		return current.ReturnToken, nil
	}

	// 旧订单只有哈希：补生成一次明文。CAS 保证并发时只写一次，
	// 后到者重读并复用同一张票据。
	lastErr := ErrOrderStateConflict
	for attempt := 0; attempt < 3; attempt++ {
		token, hash, err := GenerateOrderReturnToken()
		if err != nil {
			return "", err
		}

		result := database.DB.Model(&SubscriptionOrder{}).
			Where("id = ? AND status = ? AND return_token = ?", o.ID, OrderStatusPending, "").
			Updates(map[string]any{"return_token": token, "return_token_hash": hash})
		if result.Error != nil {
			if database.IsLockError(result.Error) {
				lastErr = result.Error
				time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
				continue
			}
			return "", result.Error
		}
		if result.RowsAffected == 1 {
			o.ReturnToken = token
			o.ReturnTokenHash = hash
			return token, nil
		}

		reloaded, err := GetSubscriptionOrderByID(o.ID)
		if err != nil {
			return "", err
		}
		if reloaded.Status != OrderStatusPending {
			return "", ErrOrderStateConflict
		}
		if reloaded.ReturnToken != "" {
			o.ReturnToken = reloaded.ReturnToken
			o.ReturnTokenHash = reloaded.ReturnTokenHash
			return reloaded.ReturnToken, nil
		}
		lastErr = ErrOrderStateConflict
		time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
	}
	return "", lastErr
}

// MarkCheckoutAt 记录订单最近一次进入收银台的时间。
func (o *SubscriptionOrder) MarkCheckoutAt(checkoutAt time.Time) error {
	if o == nil || o.ID <= 0 {
		return gorm.ErrRecordNotFound
	}
	if checkoutAt.IsZero() {
		checkoutAt = time.Now()
	}
	checkoutAt = checkoutAt.UTC()

	result := database.DB.Model(&SubscriptionOrder{}).
		Where("id = ? AND status = ?", o.ID, OrderStatusPending).
		Update("checkout_at", checkoutAt)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrOrderStateConflict
	}

	o.CheckoutAt = &checkoutAt
	return nil
}

// SetPaymentTypeIfEmpty 为升级前的旧 pending 订单补写支付方式。
//
// 只允许在订单仍为 pending 且 payment_type 为空时写入。相同值视为已补齐；
// 已有不同方式或订单已关闭返回 ErrOrderStateConflict，绝不覆盖已有选择。
func (o *SubscriptionOrder) SetPaymentTypeIfEmpty(paymentType string) error {
	if o == nil || o.ID <= 0 {
		return gorm.ErrRecordNotFound
	}
	normalized, err := normalizeOrderPaymentType(paymentType)
	if err != nil {
		return err
	}
	if normalized == "" {
		return nil
	}

	result := database.DB.Model(&SubscriptionOrder{}).
		Where("id = ? AND status = ? AND payment_type = ?", o.ID, OrderStatusPending, "").
		Update("payment_type", normalized)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		o.PaymentType = normalized
		return nil
	}

	current, err := GetSubscriptionOrderByID(o.ID)
	if err != nil {
		return err
	}
	if current.Status == OrderStatusPending && current.PaymentType == normalized {
		o.PaymentType = normalized
		return nil
	}
	return ErrOrderStateConflict
}

// normalizeOrderPaymentType 校验并去除订单支付方式的首尾空白。
// 空字符串合法，表示由网关决定；非空必须匹配渠道代码字符集。
func normalizeOrderPaymentType(paymentType string) (string, error) {
	trimmed := strings.TrimSpace(paymentType)
	if trimmed == "" {
		return "", nil
	}
	if !orderPaymentTypePattern.MatchString(trimmed) {
		return "", fmt.Errorf("%w: %q", ErrOrderPaymentTypeInvalid, trimmed)
	}
	return trimmed, nil
}

// CreateSubscriptionOrder 为付费分享创建待支付订单，并返回回跳票据明文。
// 保持旧签名兼容：不记录支付方式，等价于由网关决定。
func CreateSubscriptionOrder(share *SubscriptionShare, source string, adminID int) (*SubscriptionOrder, string, error) {
	return CreateSubscriptionOrderWithPaymentType(share, source, adminID, "")
}

// CreateSubscriptionOrderWithPaymentType 与 CreateSubscriptionOrder 相同，
// 额外把付款人选择的支付方式写入订单。
//
// 同一分享只允许一个 pending 订单：事务内对分享行加锁后复查已支付状态与待支付订单，
// 再插入订单。金额与时长在该事务里从锁定后的分享行读取，避免使用调用方的过期快照。
// 分享已在有效付费期内时返回 ErrShareAlreadyPaid，不创建订单。
func CreateSubscriptionOrderWithPaymentType(share *SubscriptionShare, source string, adminID int, paymentType string) (*SubscriptionOrder, string, error) {
	if share == nil || share.ID <= 0 {
		return nil, "", fmt.Errorf("subscription order: 分享不存在")
	}
	source = strings.TrimSpace(source)
	if !isValidOrderSource(source) {
		return nil, "", fmt.Errorf("%w: %q", ErrInvalidOrderSource, source)
	}
	paymentType, err := normalizeOrderPaymentType(paymentType)
	if err != nil {
		return nil, "", err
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
		ReturnToken:     returnToken,
		ReturnTokenHash: returnTokenHash,
		Source:          source,
		AdminID:         adminID,
		PaymentType:     paymentType,
	}

	err = database.DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockShare(tx, share.ID)
		if err != nil {
			return err
		}
		if current.BillingMode != BillingModePaid || current.PriceCents < 1 || current.DurationSeconds < 1 {
			return fmt.Errorf("%w: share_id=%d", ErrOrderBillingInvalid, share.ID)
		}
		// 通知可能在调用方读取分享之后才落库：锁定行后按最新 paid_until 再判定一次，
		// 已付费有效时不再创建待支付订单。
		if current.PaidUntil != nil && current.PaidUntil.After(time.Now().UTC()) {
			return ErrShareAlreadyPaid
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

// ConfirmPaid 确认网关支付：把待支付订单转为已支付，并延时分享的 paid_until。
//
// 返回已支付过（alreadyPaid=true）时不再延期，供重复通知直接回 success。
// 延期的基准是 max(now, 当前 paid_until)，因此提前续费会叠加而不是覆盖。
// 订单状态的条件更新与分享延期在同一事务里完成。
func (o *SubscriptionOrder) ConfirmPaid(tradeNo string, now time.Time) (bool, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return false, fmt.Errorf("subscription order: trade_no 不能为空")
	}
	return confirmSubscriptionOrderPaid(o, tradeNo, now, true, nil)
}

// ConfirmPaidManually 由管理员人工确认支付，不依赖网关交易号。
// 只允许待支付订单；同一事务内记录管理员、操作人、备注并把来源标为 admin_manual。
func (o *SubscriptionOrder) ConfirmPaidManually(adminID int, operator, note string, now time.Time) (bool, error) {
	trimmedNote := strings.TrimSpace(note)
	if len([]rune(trimmedNote)) > 255 {
		return false, ErrOrderNoteTooLong
	}
	return confirmSubscriptionOrderPaid(o, "", now, false, map[string]any{
		"source":   OrderSourceAdminManual,
		"admin_id": adminID,
		"operator": strings.TrimSpace(operator),
		"note":     trimmedNote,
	})
}

func confirmSubscriptionOrderPaid(o *SubscriptionOrder, tradeNo string, now time.Time, allowClosed bool, extra map[string]any) (bool, error) {
	if o == nil || o.ID <= 0 {
		return false, gorm.ErrRecordNotFound
	}
	if now.IsZero() {
		now = time.Now()
	}
	paidAt := now.UTC()

	var shareID int
	alreadyPaid := false
	attempts := 1
	if database.IsSQLite() {
		attempts = confirmPaidSQLiteAttempts
	}
	err := database.WithRetry(attempts, confirmPaidRetryDelay, func() error {
		alreadyPaid = false
		shareID = 0
		return database.DB.Transaction(func(tx *gorm.DB) error {
			var current SubscriptionOrder
			if err := tx.First(&current, o.ID).Error; err != nil {
				return err
			}
			if current.Status == OrderStatusPaid {
				alreadyPaid = true
				current.TradeNo = strings.TrimSpace(current.TradeNo)
				*o = current
				return nil
			}
			if current.Status != OrderStatusPending && (!allowClosed || current.Status != OrderStatusClosed) {
				return ErrOrderStateConflict
			}
			if current.DurationSeconds < 1 {
				return fmt.Errorf("%w: duration_seconds=%d", ErrOrderBillingInvalid, current.DurationSeconds)
			}

			share, err := lockShare(tx, current.ShareID)
			if err != nil {
				return err
			}
			base := paidAt
			if share.PaidUntil != nil && share.PaidUntil.After(base) {
				base = share.PaidUntil.UTC()
			}
			nextPaidUntil := base.Add(time.Duration(current.DurationSeconds) * time.Second)

			updates := map[string]any{
				"status":     OrderStatusPaid,
				"trade_no":   tradeNo,
				"paid_at":    paidAt,
				"expires_at": nextPaidUntil,
			}
			for key, value := range extra {
				updates[key] = value
			}
			query := tx.Model(&SubscriptionOrder{}).Where("id = ?", current.ID)
			if allowClosed {
				query = query.Where("status IN ?", []string{OrderStatusPending, OrderStatusClosed})
			} else {
				query = query.Where("status = ?", OrderStatusPending)
			}
			result := query.Updates(updates)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrOrderStateConflict
			}
			if err := tx.Model(&SubscriptionShare{}).
				Where("id = ?", current.ShareID).
				Update("paid_until", nextPaidUntil).Error; err != nil {
				return err
			}

			shareID = current.ShareID
			return nil
		})
	})
	if err != nil {
		return false, err
	}

	if shareID > 0 {
		if _, err := refreshSubscriptionShareCache(shareID); err != nil {
			utils.Warn("支付确认后刷新分享缓存失败: %v", err)
			invalidateSubscriptionShareCache(shareID)
		}
	}
	if fresh, err := GetSubscriptionOrderByID(o.ID); err == nil {
		*o = *fresh
	}
	return alreadyPaid, nil
}

// CreateAdminRenewalOrder 关闭旧待支付订单并创建管理员续费订单。
//
// 金额与时长取请求值并作为快照落库，不改动分享 token 与计费配置。
func CreateAdminRenewalOrder(share *SubscriptionShare, priceCents, durationSeconds int64, note string, adminID int) (*SubscriptionOrder, error) {
	if share == nil || share.ID <= 0 {
		return nil, fmt.Errorf("subscription order: 分享不存在")
	}
	if err := ValidateShareBilling(BillingModePaid, priceCents, durationSeconds); err != nil {
		return nil, err
	}
	trimmedNote := strings.TrimSpace(note)
	if len([]rune(trimmedNote)) > 255 {
		return nil, ErrOrderNoteTooLong
	}

	outTradeNo, err := epayv2.NewOutTradeNo()
	if err != nil {
		return nil, fmt.Errorf("subscription order: 生成订单号失败: %w", err)
	}

	order := &SubscriptionOrder{
		ShareID:         share.ID,
		OutTradeNo:      outTradeNo,
		Provider:        OrderProviderEpay,
		Status:          OrderStatusPending,
		AmountCents:     priceCents,
		DurationSeconds: durationSeconds,
		Source:          OrderSourceAdminRenewal,
		AdminID:         adminID,
		Note:            trimmedNote,
	}

	err = database.DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockShare(tx, share.ID)
		if err != nil {
			return err
		}
		if current.BillingMode != BillingModePaid {
			return fmt.Errorf("%w: share_id=%d", ErrOrderBillingInvalid, share.ID)
		}
		if err := tx.Model(&SubscriptionOrder{}).
			Where("share_id = ? AND status = ?", share.ID, OrderStatusPending).
			Update("status", OrderStatusClosed).Error; err != nil {
			return err
		}
		return tx.Create(order).Error
	})
	if err != nil {
		return nil, err
	}

	return order, nil
}

// SubscriptionOrderFilter 是后台订单列表的查询条件。
type SubscriptionOrderFilter struct {
	ShareID  int
	Status   string
	Page     int
	PageSize int
}

// ListSubscriptionOrders 按分享、状态分页查询订单，按 ID 倒序返回。
func ListSubscriptionOrders(filter SubscriptionOrderFilter) ([]SubscriptionOrder, int64, error) {
	build := func() *gorm.DB {
		query := database.DB.Model(&SubscriptionOrder{})
		if filter.ShareID > 0 {
			query = query.Where("share_id = ?", filter.ShareID)
		}
		if status := strings.TrimSpace(filter.Status); status != "" {
			query = query.Where("status = ?", status)
		}
		return query
	}

	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	orders := make([]SubscriptionOrder, 0)
	if err := build().
		Order("id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&orders).Error; err != nil {
		return nil, 0, err
	}

	return orders, total, nil
}
