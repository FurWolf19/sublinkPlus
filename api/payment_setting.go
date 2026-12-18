package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"sublink/models"
	"sublink/payment"
	"sublink/payment/epayv2"
	"sublink/utils"

	"github.com/gin-gonic/gin"
)

// 支付设置使用的系统设置键。私钥落库的是 EncryptLocalSecret 的密文。
const (
	paymentSettingAPIURL             = "epay_api_url"
	paymentSettingPID                = "epay_pid"
	paymentSettingMerchantPrivateKey = "epay_merchant_private_key_encrypted"
	paymentSettingPlatformPublicKey  = "epay_platform_public_key"
	paymentSettingPublicBaseURL      = "epay_public_base_url"
	paymentSettingPaymentType        = "epay_payment_type"
	paymentSettingPaymentMethods     = "epay_payment_methods"

	// paymentNotifyPath 是网关异步通知的服务端路径。
	paymentNotifyPath = "/api/v1/public/payments/epay/notify"
)

// 支付配置可判别错误。调用方据此区分“未配置”“解密失败”“配置非法”。
var (
	ErrPaymentConfigIncomplete = errors.New("payment config: 配置不完整")
	ErrPaymentConfigDecrypt    = errors.New("payment config: 商户私钥解密失败")
	ErrPaymentConfigInvalid    = errors.New("payment config: 配置无效")
)

type paymentSettingPayload struct {
	APIURL             string  `json:"api_url"`
	PID                string  `json:"pid"`
	MerchantPrivateKey string  `json:"merchant_private_key"`
	PlatformPublicKey  string  `json:"platform_public_key"`
	PublicBaseURL      string  `json:"public_base_url"`
	PaymentType        *string `json:"payment_type"`
	// PaymentMethods 缺省表示保留已存列表；显式空数组表示清空。
	PaymentMethods *[]payment.Method `json:"payment_methods"`
}

func paymentSettingKeys() []string {
	return []string{
		paymentSettingAPIURL,
		paymentSettingPID,
		paymentSettingMerchantPrivateKey,
		paymentSettingPlatformPublicKey,
		paymentSettingPublicBaseURL,
		paymentSettingPaymentType,
		paymentSettingPaymentMethods,
	}
}

func readPaymentSettings() (map[string]string, error) {
	return models.GetSettings(paymentSettingKeys())
}

func paymentSettingValue(values map[string]string, key string) string {
	return strings.TrimSpace(values[key])
}

// GetEpayConfig 读取并校验支付配置，返回可直接构造 Signer 的配置。
//
// 私钥以 EncryptLocalSecret 解密；缺字段、解密失败、密钥非法分别返回
// ErrPaymentConfigIncomplete / ErrPaymentConfigDecrypt / ErrPaymentConfigInvalid。
func GetEpayConfig() (epayv2.Config, error) {
	var cfg epayv2.Config

	values, err := readPaymentSettings()
	if err != nil {
		return cfg, fmt.Errorf("%w: 读取设置失败: %v", ErrPaymentConfigIncomplete, err)
	}

	cfg = epayv2.Config{
		APIURL:            paymentSettingValue(values, paymentSettingAPIURL),
		PID:               paymentSettingValue(values, paymentSettingPID),
		PlatformPublicKey: paymentSettingValue(values, paymentSettingPlatformPublicKey),
		PublicBaseURL:     paymentSettingValue(values, paymentSettingPublicBaseURL),
		PaymentType:       paymentSettingValue(values, paymentSettingPaymentType),
	}

	privateKeyCipher := paymentSettingValue(values, paymentSettingMerchantPrivateKey)
	if privateKeyCipher == "" {
		return cfg, fmt.Errorf("%w: %s", ErrPaymentConfigIncomplete, paymentSettingMerchantPrivateKey)
	}
	privateKey, err := models.DecryptLocalSecret(privateKeyCipher)
	if err != nil {
		return cfg, fmt.Errorf("%w: %v", ErrPaymentConfigDecrypt, err)
	}
	if strings.TrimSpace(privateKey) == "" {
		return cfg, fmt.Errorf("%w: %s", ErrPaymentConfigIncomplete, paymentSettingMerchantPrivateKey)
	}
	cfg.MerchantPrivateKey = privateKey

	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("%w: %v", ErrPaymentConfigIncomplete, err)
	}
	if _, err := epayv2.NewSigner(cfg); err != nil {
		return cfg, fmt.Errorf("%w: %v", ErrPaymentConfigInvalid, err)
	}

	return cfg, nil
}

// newEpaySigner 在 GetEpayConfig 之后再构造签名器。
func newEpaySigner() (*epayv2.Signer, epayv2.Config, error) {
	cfg, err := GetEpayConfig()
	if err != nil {
		return nil, cfg, err
	}
	signer, err := epayv2.NewSigner(cfg)
	if err != nil {
		return nil, cfg, fmt.Errorf("%w: %v", ErrPaymentConfigInvalid, err)
	}
	return signer, cfg, nil
}

// parseStoredPaymentMethods 读取库内支付方式列表；损坏时记 warn 并按无列表处理。
func parseStoredPaymentMethods(raw string) []payment.Method {
	methods, err := payment.ParseMethods(raw)
	if err != nil {
		utils.Warn("支付方式列表解析失败，按未配置处理: %v", err)
		return nil
	}
	return methods
}

// resolvePaymentMethods 按同一份设置快照计算有效方式：列表优先，旧单值回退。
// 旧单值格式非法时返回 ErrPaymentMethodInvalid，调用方据此给出可操作错误。
func resolvePaymentMethods(values map[string]string) ([]payment.Method, error) {
	configured := parseStoredPaymentMethods(paymentSettingValue(values, paymentSettingPaymentMethods))
	return payment.ResolveMethods(configured, paymentSettingValue(values, paymentSettingPaymentType))
}

// configuredPaymentMethods 读取设置并返回付款页与建单使用的有效方式。
func configuredPaymentMethods() ([]payment.Method, error) {
	values, err := readPaymentSettings()
	if err != nil {
		return nil, err
	}
	return resolvePaymentMethods(values)
}

// GetPaymentSettings 返回支付设置，私钥只给掩码与存在标记。
func GetPaymentSettings(c *gin.Context) {
	values, err := readPaymentSettings()
	if err != nil {
		utils.Error("读取支付设置失败: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "读取支付设置失败"})
		return
	}

	privateKeyCipher := paymentSettingValue(values, paymentSettingMerchantPrivateKey)
	maskedPrivateKey := ""
	if privateKeyCipher != "" {
		if plain, err := models.DecryptLocalSecret(privateKeyCipher); err == nil {
			maskedPrivateKey = models.MaskSecret(plain)
		}
	}

	methods := parseStoredPaymentMethods(paymentSettingValue(values, paymentSettingPaymentMethods))
	if methods == nil {
		methods = []payment.Method{}
	}

	utils.OkDetailed(c, "获取成功", gin.H{
		"payment_methods":     methods,
		"api_url":             paymentSettingValue(values, paymentSettingAPIURL),
		"pid":                 paymentSettingValue(values, paymentSettingPID),
		"has_private_key":     privateKeyCipher != "",
		"masked_private_key":  maskedPrivateKey,
		"platform_public_key": paymentSettingValue(values, paymentSettingPlatformPublicKey),
		"public_base_url":     paymentSettingValue(values, paymentSettingPublicBaseURL),
		"payment_type":        paymentSettingValue(values, paymentSettingPaymentType),
	})
}

// UpdatePaymentSettings 校验并原子保存支付设置。
//
// 空私钥表示保留旧值；其它字段整体覆盖。任何一项校验失败都不写库。
func UpdatePaymentSettings(c *gin.Context) {
	var req paymentSettingPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "参数错误: " + err.Error()})
		return
	}

	cfg, privateKeyCipher, methods, err := preparePaymentSettings(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": err.Error()})
		return
	}

	settings := []models.SystemSetting{
		{Key: paymentSettingAPIURL, Value: cfg.APIURL},
		{Key: paymentSettingPID, Value: cfg.PID},
		{Key: paymentSettingMerchantPrivateKey, Value: privateKeyCipher},
		{Key: paymentSettingPlatformPublicKey, Value: cfg.PlatformPublicKey},
		{Key: paymentSettingPublicBaseURL, Value: cfg.PublicBaseURL},
		{Key: paymentSettingPaymentType, Value: cfg.PaymentType},
		{Key: paymentSettingPaymentMethods, Value: methods},
	}
	if err := models.SetSettings(settings); err != nil {
		utils.Error("保存支付设置失败: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "保存支付设置失败"})
		return
	}

	utils.OkWithMsg(c, "保存成功")
}

// preparePaymentSettings 校验请求并给出待落库的整组配置、私钥密文与支付方式 JSON。
// 任何一项校验失败都不返回可落库的值，调用方据此保证不做部分写入。
func preparePaymentSettings(req paymentSettingPayload) (epayv2.Config, string, string, error) {
	var cfg epayv2.Config

	existing, err := readPaymentSettings()
	if err != nil {
		return cfg, "", "", fmt.Errorf("读取已有支付设置失败: %v", err)
	}

	privateKey := strings.TrimSpace(req.MerchantPrivateKey)
	privateKeyCipher := paymentSettingValue(existing, paymentSettingMerchantPrivateKey)
	if privateKey == "" {
		if privateKeyCipher == "" {
			return cfg, "", "", fmt.Errorf("merchant_private_key 不能为空")
		}
		plain, err := models.DecryptLocalSecret(privateKeyCipher)
		if err != nil {
			return cfg, "", "", fmt.Errorf("读取已有商户私钥失败: %v", err)
		}
		privateKey = plain
	} else {
		cipher, err := models.EncryptLocalSecret(privateKey)
		if err != nil {
			return cfg, "", "", fmt.Errorf("加密商户私钥失败: %v", err)
		}
		privateKeyCipher = cipher
	}

	cfg = epayv2.Config{
		APIURL:             strings.TrimSpace(req.APIURL),
		PID:                strings.TrimSpace(req.PID),
		MerchantPrivateKey: privateKey,
		PlatformPublicKey:  strings.TrimSpace(req.PlatformPublicKey),
		PublicBaseURL:      strings.TrimSpace(req.PublicBaseURL),
		PaymentType:        paymentSettingValue(existing, paymentSettingPaymentType),
	}
	if req.PaymentType != nil {
		cfg.PaymentType = strings.TrimSpace(*req.PaymentType)
	}

	methods, err := preparePaymentMethods(req, existing)
	if err != nil {
		return cfg, "", "", err
	}

	if _, err := epayv2.NewSigner(cfg); err != nil {
		return cfg, "", "", err
	}

	return cfg, privateKeyCipher, methods, nil
}

// preparePaymentMethods 计算待落库的支付方式 JSON：
// 缺省保留已存值，显式数组先规范化再序列化；空列表存成空字符串。
func preparePaymentMethods(req paymentSettingPayload, existing map[string]string) (string, error) {
	if req.PaymentMethods == nil {
		return paymentSettingValue(existing, paymentSettingPaymentMethods), nil
	}
	normalized, err := payment.NormalizeMethods(*req.PaymentMethods)
	if err != nil {
		return "", err
	}
	return payment.SerializeMethods(normalized)
}
