package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sublink/dto"
	"sublink/models"
	"sublink/node/protocol"
	"sublink/services/unlock"
	"sublink/utils"
	"time"

	"github.com/gin-gonic/gin"
)

func normalizeSubscriptionResidentialType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "residential", "datacenter", "untested":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeSubscriptionIPType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "native", "broadcast", "untested":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeSubscriptionQualityStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case models.QualityStatusUntested, models.QualityStatusSuccess, models.QualityStatusPartial, models.QualityStatusFailed, models.QualityStatusDisabled:
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeSubscriptionUnlockStatus(value string) string {
	return unlock.NormalizeUnlockStatus(value)
}

func parseUnlockRulesFromForm(raw string, provider string, status string, keyword string) string {
	rules := models.ParseUnlockFilterRules(raw)
	if len(rules) == 0 && (provider != "" || status != "" || keyword != "") {
		rules = []models.UnlockFilterRule{{Provider: provider, Status: status, Keyword: keyword}}
	}
	return models.BuildUnlockFilterRulesJSON(rules)
}

var subscriptionBillingFormKeys = []string{
	"BillingMode", "PriceCents", "DurationSeconds", "ExpireType", "ExpireDays", "ExpireAt",
}

// subscriptionBillingFormTouched 判断表单是否显式提交了计费字段。
// 全部缺省时更新订阅不动默认分享，兼容旧客户端。
func subscriptionBillingFormTouched(c *gin.Context) bool {
	for _, key := range subscriptionBillingFormKeys {
		if _, ok := c.GetPostForm(key); ok {
			return true
		}
	}
	return false
}

func parseSubscriptionFormInt64(c *gin.Context, key string) (int64, error) {
	raw := strings.TrimSpace(c.PostForm(key))
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s 必须是整数", key)
	}
	return value, nil
}

// parseSubscriptionBillingForm 解析并校验订阅表单里的计费字段。
// paid 必须有合法价格与时长；free 使用过期策略并清零价格/时长。
func parseSubscriptionBillingForm(c *gin.Context) (models.DefaultShareBillingOptions, error) {
	opts := models.DefaultShareBillingOptions{
		BillingMode: strings.TrimSpace(c.PostForm("BillingMode")),
	}
	if opts.BillingMode == "" {
		opts.BillingMode = models.BillingModeFree
	}

	var err error
	if opts.PriceCents, err = parseSubscriptionFormInt64(c, "PriceCents"); err != nil {
		return opts, err
	}
	if opts.DurationSeconds, err = parseSubscriptionFormInt64(c, "DurationSeconds"); err != nil {
		return opts, err
	}
	if err := models.ValidateShareBilling(opts.BillingMode, opts.PriceCents, opts.DurationSeconds); err != nil {
		return opts, err
	}

	if opts.BillingMode != models.BillingModeFree {
		// 付费分享只以 paid_until 判定有效期，忽略并清空过期字段。
		return opts, nil
	}

	expireType, err := parseSubscriptionFormInt64(c, "ExpireType")
	if err != nil {
		return opts, err
	}
	if expireType < models.ExpireTypeNever || expireType > models.ExpireTypeDateTime {
		return opts, fmt.Errorf("无效的过期类型")
	}
	expireDays, err := parseSubscriptionFormInt64(c, "ExpireDays")
	if err != nil {
		return opts, err
	}
	if expireDays < 0 {
		return opts, fmt.Errorf("过期天数不能为负")
	}
	expireAt, err := parseShareExpireAt(int(expireType), c.PostForm("ExpireAt"))
	if err != nil {
		return opts, err
	}

	opts.ExpireType = int(expireType)
	opts.ExpireDays = int(expireDays)
	opts.ExpireAt = expireAt
	return opts, nil
}

func parseSubscriptionUpdateInterval(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") {
		return 0
	}
	interval, err := strconv.ParseUint(trimmed, 10, 64)
	if err != nil {
		if numErr, ok := err.(*strconv.NumError); ok && numErr.Err == strconv.ErrRange {
			return maxSubscriptionUpdateIntervalHours
		}
		return 0
	}
	if interval > uint64(maxSubscriptionUpdateIntervalHours) {
		return maxSubscriptionUpdateIntervalHours
	}
	return int(interval)
}

func parseCommaSeparatedIntIDs(raw string) ([]int, error) {
	parts := strings.Split(raw, ",")
	ids := make([]int, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.Atoi(part)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid id %q", part)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func SubTotal(c *gin.Context) {
	var Sub models.Subcription
	subs, err := Sub.List()
	count := len(subs)
	if err != nil {
		utils.FailWithMsg(c, "取得订阅总数失败")
		return
	}
	utils.OkDetailed(c, "取得订阅总数", count)
}

// 获取订阅列表
func SubGet(c *gin.Context) {
	var Sub models.Subcription

	// 解析分页参数
	page := 0
	pageSize := 0
	if pageStr := c.Query("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
		}
	}
	if pageSizeStr := c.Query("pageSize"); pageSizeStr != "" {
		if ps, err := strconv.Atoi(pageSizeStr); err == nil && ps > 0 {
			pageSize = ps
		}
	}

	// 如果提供了分页参数，返回分页响应
	if page > 0 && pageSize > 0 {
		subs, total, err := Sub.ListPaginated(page, pageSize)
		if err != nil {
			utils.FailWithMsg(c, "获取订阅列表失败")
			return
		}
		attachDefaultShareBilling(subs)
		totalPages := 0
		if pageSize > 0 {
			totalPages = int((total + int64(pageSize) - 1) / int64(pageSize))
		}
		utils.OkDetailed(c, "获取成功", gin.H{
			"items":      subs,
			"total":      total,
			"page":       page,
			"pageSize":   pageSize,
			"totalPages": totalPages,
		})
		return
	}

	// 不带分页参数，返回全部（向后兼容）
	Subs, err := Sub.List()
	if err != nil {
		utils.FailWithMsg(c, "node list error")
		return
	}
	attachDefaultShareBilling(Subs)
	utils.OkDetailed(c, "node get", Subs)
}

// attachDefaultShareBilling 给订阅列表项附加默认分享计费快照。
// 一次批量查库，避免 N+1；查库失败只影响预填字段，不阻断列表。
func attachDefaultShareBilling(subs []models.Subcription) {
	if len(subs) == 0 {
		return
	}
	ids := make([]int, 0, len(subs))
	for _, sub := range subs {
		ids = append(ids, sub.ID)
	}
	billing, err := models.GetDefaultShareBillingBySubscriptionIDs(ids)
	if err != nil {
		utils.Warn("读取默认分享计费失败: %v", err)
		return
	}
	for i := range subs {
		subs[i].DefaultShareBilling = billing[subs[i].ID]
	}
}

func validateSubscriptionNodeNameRule(c *gin.Context, rule string) bool {
	invalid := models.ValidateNodeNameRule(rule)
	if invalid == nil {
		return true
	}
	utils.FailWithCodeI18n(c, http.StatusBadRequest, "节点命名规则中的解锁标记配置无效", "subscriptions.rename.serviceMarks.errors."+invalid.Reason,
		map[string]any{"block": invalid.Block, "provider": invalid.Provider})
	return false
}

// 添加节点
func SubAdd(c *gin.Context) {
	var sub models.Subcription
	// Device limits and client restrictions are opt-in; preserve zero values.
	if !parseSubscriptionDeviceDefaults(c, &sub) {
		return
	}
	name := c.PostForm("name")
	config := c.PostForm("config")
	nodeIds := c.PostForm("nodeIds") // 改为接收节点ID列表
	groups := c.PostForm("groups")   // 新增：分组列表
	airports := c.PostForm("airports")
	scripts := c.PostForm("scripts") // 新增：脚本列表
	ipWhitelist := c.PostForm("IPWhitelist")
	ipBlacklist := c.PostForm("IPBlacklist")
	delayTimeStr := c.PostForm("DelayTime")
	delayTime, _ := strconv.Atoi(delayTimeStr)
	minSpeedStr := c.PostForm("MinSpeed")
	minSpeed, _ := strconv.ParseFloat(minSpeedStr, 64)
	countryWhitelist := c.PostForm("CountryWhitelist")
	countryBlacklist := c.PostForm("CountryBlacklist")
	nodeNameRule := c.PostForm("NodeNameRule")
	if !validateSubscriptionNodeNameRule(c, nodeNameRule) {
		return
	}
	nodeNamePreprocess := c.PostForm("NodeNamePreprocess")
	nodeNameWhitelist := c.PostForm("NodeNameWhitelist")
	nodeNameBlacklist := c.PostForm("NodeNameBlacklist")
	tagWhitelist := c.PostForm("TagWhitelist")
	tagBlacklist := c.PostForm("TagBlacklist")
	protocolWhitelist := c.PostForm("ProtocolWhitelist")
	protocolBlacklist := c.PostForm("ProtocolBlacklist")
	deduplicationRule := c.PostForm("DeduplicationRule")
	shuffleNodes := c.PostForm("ShuffleNodes") == "true"
	refreshUsageOnRequestStr := c.PostForm("RefreshUsageOnRequest")
	refreshUsageOnRequest := refreshUsageOnRequestStr != "false" // 默认为 true
	updateInterval := parseSubscriptionUpdateInterval(c.PostForm("UpdateInterval"))
	maxFraudScoreStr := c.PostForm("MaxFraudScore")
	maxFraudScore, _ := strconv.Atoi(maxFraudScoreStr)
	onlyResidential := c.PostForm("OnlyResidential") == "true"
	onlyNative := c.PostForm("OnlyNative") == "true"
	residentialType := normalizeSubscriptionResidentialType(c.PostForm("ResidentialType"))
	ipType := normalizeSubscriptionIPType(c.PostForm("IPType"))
	qualityStatus := normalizeSubscriptionQualityStatus(c.PostForm("QualityStatus"))
	unlockProvider := models.NormalizeUnlockProvider(c.PostForm("UnlockProvider"))
	unlockStatus := normalizeSubscriptionUnlockStatus(c.PostForm("UnlockStatus"))
	unlockKeyword := strings.TrimSpace(c.PostForm("UnlockKeyword"))
	unlockRuleMode := models.NormalizeUnlockRuleMode(c.PostForm("UnlockRuleMode"))
	unlockRules := parseUnlockRulesFromForm(c.PostForm("UnlockRules"), unlockProvider, unlockStatus, unlockKeyword)
	if residentialType == "" && onlyResidential {
		residentialType = "residential"
	}
	if ipType == "" && onlyNative {
		ipType = "native"
	}

	if name == "" || (nodeIds == "" && groups == "" && airports == "") {
		utils.FailWithMsg(c, "订阅名称不能为空，且节点、分组或机场至少选择一项")
		return
	}
	if ipWhitelist != "" {
		ok := utils.IpFormatValidation(ipWhitelist)
		if !ok {
			utils.FailWithMsg(c, "IP白名单有误，请检查IP格式")
			return
		}
	}
	if ipBlacklist != "" {
		ok := utils.IpFormatValidation(ipBlacklist)
		if !ok {
			utils.FailWithMsg(c, "IP黑名单有误，请检查IP格式")
			return
		}
	}

	// 检查订阅名称是否重复
	var checkSub models.Subcription
	checkSub.Name = name
	if err := checkSub.Find(); err == nil {
		utils.FailWithMsg(c, "订阅名称不能重复")
		return
	}

	// 计费字段在写库前一次性校验，非法输入不留下订阅与分享。
	billingOpts := models.DefaultShareBillingOptions{BillingMode: models.BillingModeFree}
	if subscriptionBillingFormTouched(c) {
		parsed, err := parseSubscriptionBillingForm(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "计费配置无效: " + err.Error()})
			return
		}
		billingOpts = parsed
	}

	sub.Nodes = []models.Node{}
	if nodeIds != "" {
		nodeNameSet := make(map[string]bool) // 按节点名称去重（Clash等客户端不支持重名节点）
		for _, v := range strings.Split(nodeIds, ",") {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			id, err := strconv.Atoi(v)
			if err != nil {
				continue
			}
			var node models.Node
			node.ID = id
			err = node.GetByID() // 直接用ID获取节点
			if err != nil {
				continue
			}
			// 按节点名称去重，同名节点只保留第一个
			if !nodeNameSet[node.Name] {
				nodeNameSet[node.Name] = true
				sub.Nodes = append(sub.Nodes, node)
			}
		}
	}

	sub.Config = config
	sub.Name = name
	if !parseSubscriptionDeviceDefaults(c, &sub) {
		return
	}
	sub.IPWhitelist = ipWhitelist
	sub.IPBlacklist = ipBlacklist
	sub.DelayTime = delayTime
	sub.MinSpeed = minSpeed
	sub.CountryWhitelist = countryWhitelist
	sub.CountryBlacklist = countryBlacklist
	sub.NodeNameRule = nodeNameRule
	sub.NodeNamePreprocess = nodeNamePreprocess
	sub.NodeNameWhitelist = nodeNameWhitelist
	sub.NodeNameBlacklist = nodeNameBlacklist
	sub.TagWhitelist = tagWhitelist
	sub.TagBlacklist = tagBlacklist
	sub.ProtocolWhitelist = protocolWhitelist
	sub.ProtocolBlacklist = protocolBlacklist
	sub.DeduplicationRule = deduplicationRule
	sub.ShuffleNodes = shuffleNodes
	sub.RefreshUsageOnRequest = refreshUsageOnRequest
	sub.UpdateInterval = updateInterval
	sub.MaxFraudScore = maxFraudScore
	sub.OnlyResidential = residentialType == "residential"
	sub.OnlyNative = ipType == "native"
	sub.ResidentialType = residentialType
	sub.IPType = ipType
	sub.QualityStatus = qualityStatus
	sub.UnlockProvider = unlockProvider
	sub.UnlockStatus = unlockStatus
	sub.UnlockKeyword = unlockKeyword
	sub.UnlockRules = unlockRules
	sub.UnlockRuleMode = unlockRuleMode
	sub.CreateDate = time.Now().Format("2006-01-02 15:04:05")

	err := sub.Add()
	if err != nil {
		utils.FailWithMsg(c, "添加失败")
		return
	}

	// 添加节点关系
	if len(sub.Nodes) > 0 {
		err = sub.AddNode()
		if err != nil {
			utils.FailWithMsg(c, err.Error())
			return
		}
	}

	// 添加分组关系
	if groups != "" {
		err = sub.AddGroups(strings.Split(groups, ","))
		if err != nil {
			utils.FailWithMsg(c, err.Error())
			return
		}
	}

	airportIDs, err := parseCommaSeparatedIntIDs(airports)
	if err != nil {
		utils.FailWithMsg(c, "机场ID格式有误")
		return
	}
	if airports != "" && len(airportIDs) == 0 {
		utils.FailWithMsg(c, "机场ID不能为空")
		return
	}
	if len(airportIDs) > 0 {
		err = sub.AddAirports(airportIDs)
		if err != nil {
			utils.FailWithMsg(c, err.Error())
			return
		}
	}

	// 添加脚本关系
	if scripts != "" {
		scriptIDs := make([]int, 0)
		for _, s := range strings.Split(scripts, ",") {
			id, err := strconv.Atoi(s)
			if err == nil {
				scriptIDs = append(scriptIDs, id)
			}
		}
		if len(scriptIDs) > 0 {
			err = sub.AddScripts(scriptIDs)
			if err != nil {
				utils.FailWithMsg(c, err.Error())
				return
			}
		}
	}

	// 为新订阅创建默认分享链接，并写入创建时设置的计费与过期配置
	if err := models.CreateDefaultShareForSubscriptionWithBilling(sub.ID, billingOpts); err != nil {
		utils.Warn("创建默认分享链接失败: %v", err)
	}

	utils.OkWithMsg(c, "添加成功")
}

// 更新节点
func SubUpdate(c *gin.Context) {
	var sub models.Subcription
	name := c.PostForm("name")
	oldname := c.PostForm("oldname")
	config := c.PostForm("config")
	nodeIds := c.PostForm("nodeIds") // 改为接收节点ID列表
	groups := c.PostForm("groups")   // 新增：分组列表
	airports := c.PostForm("airports")
	scripts := c.PostForm("scripts") // 新增：脚本列表
	ipWhitelist := c.PostForm("IPWhitelist")
	ipBlacklist := c.PostForm("IPBlacklist")
	delayTimeStr := c.PostForm("DelayTime")
	delayTime, _ := strconv.Atoi(delayTimeStr)
	minSpeedStr := c.PostForm("MinSpeed")
	minSpeed, _ := strconv.ParseFloat(minSpeedStr, 64)
	countryWhitelist := c.PostForm("CountryWhitelist")
	countryBlacklist := c.PostForm("CountryBlacklist")
	nodeNameRule := c.PostForm("NodeNameRule")
	if !validateSubscriptionNodeNameRule(c, nodeNameRule) {
		return
	}
	nodeNamePreprocess := c.PostForm("NodeNamePreprocess")
	nodeNameWhitelist := c.PostForm("NodeNameWhitelist")
	nodeNameBlacklist := c.PostForm("NodeNameBlacklist")
	tagWhitelist := c.PostForm("TagWhitelist")
	tagBlacklist := c.PostForm("TagBlacklist")
	protocolWhitelist := c.PostForm("ProtocolWhitelist")
	protocolBlacklist := c.PostForm("ProtocolBlacklist")
	deduplicationRule := c.PostForm("DeduplicationRule")
	shuffleNodes := c.PostForm("ShuffleNodes") == "true"
	refreshUsageOnRequestStr := c.PostForm("RefreshUsageOnRequest")
	refreshUsageOnRequest := refreshUsageOnRequestStr != "false" // 默认为 true
	updateInterval := parseSubscriptionUpdateInterval(c.PostForm("UpdateInterval"))
	maxFraudScoreStr := c.PostForm("MaxFraudScore")
	maxFraudScore, _ := strconv.Atoi(maxFraudScoreStr)
	onlyResidential := c.PostForm("OnlyResidential") == "true"
	onlyNative := c.PostForm("OnlyNative") == "true"
	residentialType := normalizeSubscriptionResidentialType(c.PostForm("ResidentialType"))
	ipType := normalizeSubscriptionIPType(c.PostForm("IPType"))
	qualityStatus := normalizeSubscriptionQualityStatus(c.PostForm("QualityStatus"))
	unlockProvider := models.NormalizeUnlockProvider(c.PostForm("UnlockProvider"))
	unlockStatus := normalizeSubscriptionUnlockStatus(c.PostForm("UnlockStatus"))
	unlockKeyword := strings.TrimSpace(c.PostForm("UnlockKeyword"))
	unlockRuleMode := models.NormalizeUnlockRuleMode(c.PostForm("UnlockRuleMode"))
	unlockRules := parseUnlockRulesFromForm(c.PostForm("UnlockRules"), unlockProvider, unlockStatus, unlockKeyword)
	if residentialType == "" && onlyResidential {
		residentialType = "residential"
	}
	if ipType == "" && onlyNative {
		ipType = "native"
	}

	if name == "" || (nodeIds == "" && groups == "" && airports == "") {
		utils.FailWithMsg(c, "订阅名称不能为空，且节点、分组或机场至少选择一项")
		return
	}
	if ipWhitelist != "" {
		ok := utils.IpFormatValidation(ipWhitelist)
		if !ok {
			utils.FailWithMsg(c, "IP白名单有误，请检查IP格式")
			return
		}
	}
	if ipBlacklist != "" {
		ok := utils.IpFormatValidation(ipBlacklist)
		if !ok {
			utils.FailWithMsg(c, "IP黑名单有误，请检查IP格式")
			return
		}
	}

	// 检查订阅名称是否重复
	if name != oldname {
		var checkSub models.Subcription
		checkSub.Name = name
		if err := checkSub.Find(); err == nil {
			utils.FailWithMsg(c, "订阅名称不能重复")
			return
		}
	}

	billingTouched := subscriptionBillingFormTouched(c)
	billingOpts := models.DefaultShareBillingOptions{BillingMode: models.BillingModeFree}
	if billingTouched {
		parsed, parseErr := parseSubscriptionBillingForm(c)
		if parseErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "计费配置无效: " + parseErr.Error()})
			return
		}
		billingOpts = parsed
	}

	// 查找旧节点
	sub.Name = oldname
	err := sub.Find()
	if err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}
	// 更新节点
	sub.Config = config
	sub.Name = name
	sub.CreateDate = time.Now().Format("2006-01-02 15:04:05")
	sub.Nodes = []models.Node{}
	if nodeIds != "" {
		nodeNameSet := make(map[string]bool) // 按节点名称去重（Clash等客户端不支持重名节点）
		for _, v := range strings.Split(nodeIds, ",") {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			id, err := strconv.Atoi(v)
			if err != nil {
				continue
			}
			var node models.Node
			node.ID = id
			err = node.GetByID() // 直接用ID获取节点
			if err != nil {
				continue
			}
			// 按节点名称去重，同名节点只保留第一个
			if !nodeNameSet[node.Name] {
				nodeNameSet[node.Name] = true
				sub.Nodes = append(sub.Nodes, node)
			}
		}
	}
	if !parseSubscriptionDeviceDefaults(c, &sub) {
		return
	}
	sub.IPWhitelist = ipWhitelist
	sub.IPBlacklist = ipBlacklist
	sub.DelayTime = delayTime
	sub.MinSpeed = minSpeed
	sub.CountryWhitelist = countryWhitelist
	sub.CountryBlacklist = countryBlacklist
	sub.NodeNameRule = nodeNameRule
	sub.NodeNamePreprocess = nodeNamePreprocess
	sub.NodeNameWhitelist = nodeNameWhitelist
	sub.NodeNameBlacklist = nodeNameBlacklist
	sub.TagWhitelist = tagWhitelist
	sub.TagBlacklist = tagBlacklist
	sub.ProtocolWhitelist = protocolWhitelist
	sub.ProtocolBlacklist = protocolBlacklist
	sub.DeduplicationRule = deduplicationRule
	sub.ShuffleNodes = shuffleNodes
	sub.RefreshUsageOnRequest = refreshUsageOnRequest
	sub.UpdateInterval = updateInterval
	sub.MaxFraudScore = maxFraudScore
	sub.OnlyResidential = residentialType == "residential"
	sub.OnlyNative = ipType == "native"
	sub.ResidentialType = residentialType
	sub.IPType = ipType
	sub.QualityStatus = qualityStatus
	sub.UnlockProvider = unlockProvider
	sub.UnlockStatus = unlockStatus
	sub.UnlockKeyword = unlockKeyword
	sub.UnlockRules = unlockRules
	sub.UnlockRuleMode = unlockRuleMode
	err = sub.Update()
	if err != nil {
		utils.FailWithMsg(c, "更新失败")
		return
	}

	// 更新节点关系
	err = sub.UpdateNodes()
	if err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}

	// 更新分组关系
	if groups != "" {
		err = sub.UpdateGroups(strings.Split(groups, ","))
	} else {
		err = sub.UpdateGroups([]string{})
	}
	if err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}

	airportIDs, err := parseCommaSeparatedIntIDs(airports)
	if err != nil {
		utils.FailWithMsg(c, "机场ID格式有误")
		return
	}
	if airports != "" && len(airportIDs) == 0 {
		utils.FailWithMsg(c, "机场ID不能为空")
		return
	}
	err = sub.UpdateAirports(airportIDs)
	if err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}

	// 更新脚本关系
	if scripts != "" {
		scriptIDs := make([]int, 0)
		for _, s := range strings.Split(scripts, ",") {
			id, err := strconv.Atoi(s)
			if err == nil {
				scriptIDs = append(scriptIDs, id)
			}
		}
		err = sub.UpdateScripts(scriptIDs)
	} else {
		err = sub.UpdateScripts([]int{})
	}
	if err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}

	// 计费字段同步到默认分享，token 保持不变；按计费模式归一化有效期。
	// 用 DB 直读的 legacy 默认分享定位，避免被禁用或缓存影响而改到其它分享。
	if billingTouched {
		share, shareErr := models.GetDefaultShareRecordForSubscription(sub.ID)
		if shareErr != nil {
			utils.Warn("查找默认分享失败，跳过分计费同步: %v", shareErr)
		} else if err := share.UpdateFields(map[string]any{
			"billing_mode":     billingOpts.BillingMode,
			"price_cents":      billingOpts.PriceCents,
			"duration_seconds": billingOpts.DurationSeconds,
			"expire_type":      billingOpts.ExpireType,
			"expire_days":      billingOpts.ExpireDays,
			"expire_at":        billingOpts.ExpireAt,
		}); err != nil {
			utils.FailWithMsg(c, "更新默认分享计费失败: "+err.Error())
			return
		}
	}

	utils.OkWithMsg(c, "更新成功")
}

// 删除节点
func SubDel(c *gin.Context) {
	var sub models.Subcription
	id := c.Query("id")
	if id == "" {
		utils.FailWithMsg(c, "id 不能为空")
		return
	}
	x, _ := strconv.Atoi(id)
	sub.ID = x
	err := sub.Find()
	if err != nil {
		utils.FailWithMsg(c, "查找失败")
		return
	}
	err = sub.Del()
	if err != nil {
		utils.FailWithMsg(c, "删除失败")
		return
	}
	utils.OkWithMsg(c, "删除成功")
}

// SubCopy 复制订阅
func SubCopy(c *gin.Context) {
	var sub models.Subcription
	id := c.Query("id")
	if id == "" {
		utils.FailWithMsg(c, "id 不能为空")
		return
	}
	x, err := strconv.Atoi(id)
	if err != nil {
		utils.FailWithMsg(c, "id 格式错误")
		return
	}
	sub.ID = x
	err = sub.Find()
	if err != nil {
		utils.FailWithMsg(c, "订阅不存在")
		return
	}

	// 执行复制
	newSub, err := sub.Copy()
	if err != nil {
		utils.FailWithMsg(c, "复制失败: "+err.Error())
		return
	}

	utils.OkDetailed(c, "复制成功", newSub)
}

func SubSort(c *gin.Context) {
	var subNodeSort dto.SubcriptionNodeSortUpdate
	err := c.BindJSON(&subNodeSort)
	if err != nil {
		utils.FailWithMsg(c, "参数错误: "+err.Error())
		return
	}

	var sub models.Subcription
	sub.ID = subNodeSort.ID
	err = sub.Sort(subNodeSort)

	if err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}
	utils.OkWithMsg(c, "更新排序成功")
}

// SubBatchSort 批量排序订阅节点
func SubBatchSort(c *gin.Context) {
	var req dto.BatchSortRequest
	if err := c.BindJSON(&req); err != nil {
		utils.FailWithMsg(c, "参数错误: "+err.Error())
		return
	}

	// 验证排序字段
	validSortBy := map[string]bool{
		"source": true, "name": true, "protocol": true,
		"delay": true, "speed": true, "country": true,
	}
	if !validSortBy[req.SortBy] {
		utils.FailWithMsg(c, "无效的排序字段")
		return
	}

	// 验证排序方向
	if req.SortOrder != "asc" && req.SortOrder != "desc" {
		utils.FailWithMsg(c, "无效的排序方向")
		return
	}

	var sub models.Subcription
	sub.ID = req.ID
	if err := sub.Find(); err != nil {
		utils.FailWithMsg(c, "订阅不存在")
		return
	}

	if err := sub.BatchSort(req.SortBy, req.SortOrder); err != nil {
		utils.FailWithMsg(c, err.Error())
		return
	}

	utils.OkWithMsg(c, "批量排序成功")
}

// GetProtocolMeta 获取协议元数据（协议列表及其可用字段）
func GetProtocolMeta(c *gin.Context) {
	meta := protocol.GetAllProtocolMeta()
	utils.OkDetailed(c, "获取成功", meta)
}

// GetNodeFieldsMeta 获取节点通用字段元数据
func GetNodeFieldsMeta(c *gin.Context) {
	utils.OkDetailed(c, "获取成功", gin.H{
		"fields":          models.GetNodeFieldsMeta(),
		"conditionFields": models.GetNodeConditionFields(),
	})
}

func parseSubscriptionDeviceDefaults(c *gin.Context, sub *models.Subcription) bool {
	if raw, present := c.GetPostForm("DefaultMaxDevices"); present {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > 10000 {
			utils.FailWithMsg(c, "设备上限必须是 0 到 10000 之间的整数")
			return false
		}
		sub.DefaultMaxDevices = value
	}
	return true
}
