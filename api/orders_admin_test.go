package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"sublink/database"
	"sublink/models"

	"github.com/gin-gonic/gin"
)

const orderAdminUsername = "orders-admin"

// setupOrdersAdminTest 准备门禁夹具、支付配置与一个可解析的管理员用户。
func setupOrdersAdminTest(t *testing.T) *models.User {
	t.Helper()

	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	if err := database.DB.AutoMigrate(&models.User{}); err != nil {
		t.Fatalf("auto migrate users: %v", err)
	}
	// 直接落库，跳过 bcrypt：这些用例只需要按用户名查到主键。
	admin := &models.User{Username: orderAdminUsername, Password: "not-used", Role: "admin", Nickname: "Orders Admin"}
	if err := database.DB.Create(admin).Error; err != nil {
		t.Fatalf("create admin user: %v", err)
	}
	return admin
}

// performOrderAdminRequest 在带登录身份与路径参数的 Gin 上下文里调用处理器。
func performOrderAdminRequest(t *testing.T, handler gin.HandlerFunc, method, target string, params gin.Params, payload any) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		body = bytes.NewReader(raw)
	}

	request := httptest.NewRequestWithContext(t.Context(), method, target, body)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = request
	ginContext.Params = params
	ginContext.Set("username", orderAdminUsername)
	handler(ginContext)
	return recorder
}

func orderIDParams(id string) gin.Params {
	return gin.Params{{Key: "id", Value: id}}
}

func newOrderAdminShare(t *testing.T, token string, priceCents, durationSeconds int64, paidUntil *time.Time) *models.SubscriptionShare {
	t.Helper()

	newGateShare(t, gateShareOptions{Token: token, LinkName: token + " node"})
	return setShareBillingFields(t, token, models.BillingModePaid, priceCents, durationSeconds, paidUntil)
}

func mustCreatePendingOrder(t *testing.T, share *models.SubscriptionShare) *models.SubscriptionOrder {
	t.Helper()

	order, _, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create pending order: %v", err)
	}
	return order
}

func decodeOrderData(t *testing.T, recorder *httptest.ResponseRecorder) models.SubscriptionOrder {
	t.Helper()

	var order models.SubscriptionOrder
	if err := json.Unmarshal(decodeAPIResponse(t, recorder).Data, &order); err != nil {
		t.Fatalf("unmarshal order: %v", err)
	}
	return order
}

type orderListData struct {
	List     []models.SubscriptionOrder `json:"list"`
	Total    int64                      `json:"total"`
	Page     int                        `json:"page"`
	PageSize int                        `json:"page_size"`
}

func decodeOrderList(t *testing.T, recorder *httptest.ResponseRecorder) orderListData {
	t.Helper()

	var data orderListData
	if err := json.Unmarshal(decodeAPIResponse(t, recorder).Data, &data); err != nil {
		t.Fatalf("unmarshal order list: %v", err)
	}
	return data
}

func TestListOrdersFiltersAndPaginates(t *testing.T) {
	setupOrdersAdminTest(t)

	shareA := newOrderAdminShare(t, "orders-list-a", 990, 30*24*60*60, nil)
	shareB := newOrderAdminShare(t, "orders-list-b", 500, 24*60*60, nil)
	orderA := mustCreatePendingOrder(t, shareA)
	orderB := mustCreatePendingOrder(t, shareB)
	if _, err := orderB.ConfirmPaid("trade-list", time.Now()); err != nil {
		t.Fatalf("confirm order B: %v", err)
	}

	all := performOrderAdminRequest(t, ListOrders, http.MethodGet, "/api/v1/orders", nil, nil)
	if all.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", all.Code, all.Body.String())
	}
	allData := decodeOrderList(t, all)
	if allData.Total != 2 || len(allData.List) != 2 {
		t.Fatalf("total=%d len=%d, want 2/2", allData.Total, len(allData.List))
	}
	if allData.List[0].ID != orderB.ID {
		t.Fatalf("list not ordered by id desc: first=%d, want %d", allData.List[0].ID, orderB.ID)
	}
	if allData.Page != 1 || allData.PageSize != 20 {
		t.Fatalf("default page=%d page_size=%d", allData.Page, allData.PageSize)
	}

	pending := performOrderAdminRequest(t, ListOrders, http.MethodGet, "/api/v1/orders?status=pending", nil, nil)
	pendingData := decodeOrderList(t, pending)
	if pendingData.Total != 1 || pendingData.List[0].ID != orderA.ID {
		t.Fatalf("pending filter total=%d list=%+v", pendingData.Total, pendingData.List)
	}

	byShare := performOrderAdminRequest(t, ListOrders, http.MethodGet, "/api/v1/orders?share_id="+itoa(shareB.ID), nil, nil)
	byShareData := decodeOrderList(t, byShare)
	if byShareData.Total != 1 || byShareData.List[0].ID != orderB.ID {
		t.Fatalf("share filter total=%d list=%+v", byShareData.Total, byShareData.List)
	}

	paged := performOrderAdminRequest(t, ListOrders, http.MethodGet, "/api/v1/orders?page=2&page_size=1", nil, nil)
	pagedData := decodeOrderList(t, paged)
	if pagedData.Total != 2 || len(pagedData.List) != 1 {
		t.Fatalf("paged total=%d len=%d", pagedData.Total, len(pagedData.List))
	}
	if pagedData.List[0].ID != orderA.ID {
		t.Fatalf("second page first id=%d, want %d", pagedData.List[0].ID, orderA.ID)
	}
}

func itoa(value int) string {
	return strconv.Itoa(value)
}

func TestListOrdersRejectsUnknownStatus(t *testing.T) {
	setupOrdersAdminTest(t)

	recorder := performOrderAdminRequest(t, ListOrders, http.MethodGet, "/api/v1/orders?status=refunded", nil, nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestGetOrderDetail(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-detail", 990, 30*24*60*60, nil)
	order := mustCreatePendingOrder(t, share)

	recorder := performOrderAdminRequest(t, GetOrder, http.MethodGet, "/api/v1/orders/"+itoa(order.ID), orderIDParams(itoa(order.ID)), nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeOrderData(t, recorder)
	if detail.OutTradeNo != order.OutTradeNo || detail.ShareID != share.ID {
		t.Fatalf("detail=%+v", detail)
	}
	if bytes.Contains(recorder.Body.Bytes(), []byte(order.ReturnTokenHash)) {
		t.Fatal("order detail leaks the return token hash")
	}
}

func TestGetOrderNotFoundAndInvalidID(t *testing.T) {
	setupOrdersAdminTest(t)

	missing := performOrderAdminRequest(t, GetOrder, http.MethodGet, "/api/v1/orders/99999", orderIDParams("99999"), nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", missing.Code, missing.Body.String())
	}

	invalid := performOrderAdminRequest(t, GetOrder, http.MethodGet, "/api/v1/orders/abc", orderIDParams("abc"), nil)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", invalid.Code, invalid.Body.String())
	}
}

func TestRenewOrderClosesOldPendingAndKeepsShareToken(t *testing.T) {
	admin := setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-renew", 990, 30*24*60*60, nil)
	old := mustCreatePendingOrder(t, share)

	payload := map[string]any{
		"share_id":         share.ID,
		"price_cents":      500,
		"duration_seconds": 24 * 60 * 60,
		"note":             "管理员续费",
	}
	recorder := performOrderAdminRequest(t, RenewOrder, http.MethodPost, "/api/v1/orders/renew", nil, payload)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	order := decodeOrderData(t, recorder)
	if order.Status != models.OrderStatusPending || order.Source != models.OrderSourceAdminRenewal {
		t.Fatalf("status=%q source=%q", order.Status, order.Source)
	}
	if order.AmountCents != 500 || order.DurationSeconds != 24*60*60 {
		t.Fatalf("snapshot amount=%d duration=%d", order.AmountCents, order.DurationSeconds)
	}
	if order.Note != "管理员续费" || order.AdminID != admin.ID {
		t.Fatalf("note=%q admin_id=%d", order.Note, order.AdminID)
	}
	if order.ID == old.ID {
		t.Fatal("renew reused the old order")
	}

	storedOld, err := models.GetSubscriptionOrderByID(old.ID)
	if err != nil {
		t.Fatalf("reload old order: %v", err)
	}
	if storedOld.Status != models.OrderStatusClosed {
		t.Fatalf("old order status=%q, want closed", storedOld.Status)
	}

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.Token != share.Token {
		t.Fatal("renew changed the share token")
	}
	if reloaded.PriceCents != 990 || reloaded.DurationSeconds != 30*24*60*60 {
		t.Fatalf("renew overwrote billing config: price=%d duration=%d", reloaded.PriceCents, reloaded.DurationSeconds)
	}
	if reloaded.PaidUntil != nil {
		t.Fatalf("renew granted entitlement without payment: %v", reloaded.PaidUntil)
	}

	pending, err := models.GetPendingSubscriptionOrderByShareID(share.ID)
	if err != nil {
		t.Fatalf("load pending: %v", err)
	}
	if pending.ID != order.ID {
		t.Fatalf("pending order id=%d, want %d", pending.ID, order.ID)
	}
}

func TestRenewOrderRejectsInvalidBilling(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-renew-invalid", 990, 30*24*60*60, nil)

	cases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name:    "zero price",
			payload: map[string]any{"share_id": share.ID, "price_cents": 0, "duration_seconds": 24 * 60 * 60},
		},
		{
			name:    "short duration",
			payload: map[string]any{"share_id": share.ID, "price_cents": 500, "duration_seconds": 3600},
		},
		{
			name:    "unknown share",
			payload: map[string]any{"share_id": 99999, "price_cents": 500, "duration_seconds": 24 * 60 * 60},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := performOrderAdminRequest(t, RenewOrder, http.MethodPost, "/api/v1/orders/renew", nil, tc.payload)
			if recorder.Code != http.StatusBadRequest && recorder.Code != http.StatusNotFound {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}

	var count int64
	if err := database.DB.Model(&models.SubscriptionOrder{}).Where("share_id = ?", share.ID).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 0 {
		t.Fatalf("rejected renewals created %d order(s)", count)
	}
}

func TestMarkOrderPaidExtendsFromConfirmation(t *testing.T) {
	admin := setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-mark-paid", 990, 30*24*60*60, nil)
	order := mustCreatePendingOrder(t, share)

	before := time.Now()
	recorder := performOrderAdminRequest(t, MarkOrderPaid, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/mark-paid", orderIDParams(itoa(order.ID)),
		map[string]any{"note": "线下转账"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	paid := decodeOrderData(t, recorder)
	if paid.Status != models.OrderStatusPaid || paid.Source != models.OrderSourceAdminManual {
		t.Fatalf("status=%q source=%q", paid.Status, paid.Source)
	}
	if paid.Note != "线下转账" || paid.AdminID != admin.ID {
		t.Fatalf("note=%q admin_id=%d", paid.Note, paid.AdminID)
	}
	if paid.Operator != orderAdminUsername {
		t.Fatalf("operator=%q, want %q", paid.Operator, orderAdminUsername)
	}
	if paid.PaidAt == nil || paid.ExpiresAt == nil {
		t.Fatal("manual confirmation did not set paid_at/expires_at")
	}
	wantExpires := paid.PaidAt.Add(30 * 24 * time.Hour)
	if diff := paid.ExpiresAt.Sub(wantExpires); diff < -time.Second || diff > time.Second {
		t.Fatalf("expires_at=%v, want %v", paid.ExpiresAt, wantExpires)
	}

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil == nil {
		t.Fatal("manual confirmation did not extend paid_until")
	}
	if reloaded.PaidUntil.Before(before.Add(30 * 24 * time.Hour)) {
		t.Fatalf("paid_until=%v too early (before=%v)", reloaded.PaidUntil, before)
	}
	snapshot := *reloaded.PaidUntil

	repeat := performOrderAdminRequest(t, MarkOrderPaid, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/mark-paid", orderIDParams(itoa(order.ID)),
		map[string]any{"note": "重复确认"})
	if repeat.Code != http.StatusConflict {
		t.Fatalf("repeat status=%d body=%s, want 409", repeat.Code, repeat.Body.String())
	}

	reloaded, err = models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if !reloaded.PaidUntil.Equal(snapshot) {
		t.Fatalf("repeat confirmation extended paid_until: %v -> %v", snapshot, reloaded.PaidUntil)
	}
}

func TestMarkOrderPaidStacksOnFuturePaidUntil(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-mark-paid-stack", 990, 24*60*60, nil)
	order := mustCreatePendingOrder(t, share)

	// 订单创建后分享进入新的付费期：提前续费补单必须叠加在未来的 paid_until 上。
	// 先建单再置 paid_until，符合"已付费有效时不新建待支付订单"的约束。
	future := time.Now().Add(time.Hour)
	if err := database.DB.Model(&models.SubscriptionShare{}).
		Where("id = ?", share.ID).
		Update("paid_until", future).Error; err != nil {
		t.Fatalf("set paid_until: %v", err)
	}

	recorder := performOrderAdminRequest(t, MarkOrderPaid, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/mark-paid", orderIDParams(itoa(order.ID)),
		map[string]any{"note": "提前续费补单"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	want := future.Add(24 * time.Hour)
	if diff := reloaded.PaidUntil.Sub(want); diff < -time.Second || diff > time.Second {
		t.Fatalf("paid_until=%v, want about %v", reloaded.PaidUntil, want)
	}

	gate := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateClashUA)
	if gate.Code != http.StatusOK {
		t.Fatalf("paid share not accessible right after manual confirmation: status=%d", gate.Code)
	}
}

func TestMarkOrderPaidRejectsClosedOrder(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-mark-paid-closed", 990, 24*60*60, nil)
	order := mustCreatePendingOrder(t, share)
	if err := order.Close(); err != nil {
		t.Fatalf("close order: %v", err)
	}

	recorder := performOrderAdminRequest(t, MarkOrderPaid, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/mark-paid", orderIDParams(itoa(order.ID)),
		map[string]any{"note": "已关闭补单"})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil != nil {
		t.Fatalf("closed order granted entitlement: %v", reloaded.PaidUntil)
	}
}

func TestMarkOrderPaidRequiresNote(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-mark-paid-note", 990, 24*60*60, nil)
	order := mustCreatePendingOrder(t, share)

	cases := []struct {
		name    string
		payload any
	}{
		{name: "empty body", payload: nil},
		{name: "missing note", payload: map[string]any{}},
		{name: "whitespace note", payload: map[string]any{"note": "   "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := performOrderAdminRequest(t, MarkOrderPaid, http.MethodPost,
				"/api/v1/orders/"+itoa(order.ID)+"/mark-paid", orderIDParams(itoa(order.ID)), tc.payload)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
			}
		})
	}

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("status=%q, want pending", stored.Status)
	}
}

func TestOrderNoteLengthLimit(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-note-length", 990, 24*60*60, nil)
	tooLong := strings.Repeat("备", 256)

	renew := performOrderAdminRequest(t, RenewOrder, http.MethodPost, "/api/v1/orders/renew", nil, map[string]any{
		"share_id":         share.ID,
		"price_cents":      500,
		"duration_seconds": 24 * 60 * 60,
		"note":             tooLong,
	})
	if renew.Code != http.StatusBadRequest {
		t.Fatalf("overlong renew status=%d body=%s, want 400", renew.Code, renew.Body.String())
	}
	if !strings.Contains(renew.Body.String(), "备注最多 255 字") {
		t.Fatalf("overlong renew body=%s, want readable message", renew.Body.String())
	}
	var count int64
	if err := database.DB.Model(&models.SubscriptionOrder{}).Where("share_id = ?", share.ID).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 0 {
		t.Fatalf("overlong note created %d order(s)", count)
	}

	accepted := performOrderAdminRequest(t, RenewOrder, http.MethodPost, "/api/v1/orders/renew", nil, map[string]any{
		"share_id":         share.ID,
		"price_cents":      500,
		"duration_seconds": 24 * 60 * 60,
		"note":             strings.Repeat("备", 255),
	})
	if accepted.Code != http.StatusOK {
		t.Fatalf("255-char note status=%d body=%s, want 200", accepted.Code, accepted.Body.String())
	}

	order := mustPendingGateOrder(t, share.ID)
	markPaid := performOrderAdminRequest(t, MarkOrderPaid, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/mark-paid", orderIDParams(itoa(order.ID)),
		map[string]any{"note": tooLong})
	if markPaid.Code != http.StatusBadRequest {
		t.Fatalf("overlong mark-paid status=%d body=%s, want 400", markPaid.Code, markPaid.Body.String())
	}
	if !strings.Contains(markPaid.Body.String(), "备注最多 255 字") {
		t.Fatalf("overlong mark-paid body=%s, want readable message", markPaid.Body.String())
	}

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("overlong note changed order status to %q", stored.Status)
	}
}

func TestCloseOrder(t *testing.T) {
	setupOrdersAdminTest(t)

	share := newOrderAdminShare(t, "orders-close", 990, 24*60*60, nil)
	order := mustCreatePendingOrder(t, share)

	recorder := performOrderAdminRequest(t, CloseOrder, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/close", orderIDParams(itoa(order.ID)), nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	closed := decodeOrderData(t, recorder)
	if closed.Status != models.OrderStatusClosed {
		t.Fatalf("status=%q, want closed", closed.Status)
	}

	repeat := performOrderAdminRequest(t, CloseOrder, http.MethodPost,
		"/api/v1/orders/"+itoa(order.ID)+"/close", orderIDParams(itoa(order.ID)), nil)
	if repeat.Code != http.StatusConflict {
		t.Fatalf("repeat status=%d body=%s, want 409", repeat.Code, repeat.Body.String())
	}
}
