package service

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// BailianSpecItem 是某个 Key 下「模型 × 方向 × 分辨率」的用量与成本。
type BailianSpecItem struct {
	Direction        string  `json:"direction"`
	Resolution       string  `json:"resolution"`
	Usage            float64 `json:"usage"`
	UsageUnit        string  `json:"usage_unit"`
	Amount           float64 `json:"amount"`
	HasCustomerPrice bool    `json:"has_customer_price"`
	CustomerPrice    float64 `json:"customer_price"`
}

// BailianModelItem 是某个 Key 下某模型的汇总。
type BailianModelItem struct {
	Model         string            `json:"model"`
	Amount        float64           `json:"amount"`
	Original      float64           `json:"original"`
	HasDiscount   bool              `json:"has_discount"`
	Discount      float64           `json:"discount"`
	CustomerPrice float64           `json:"customer_price"`
	Specs         []BailianSpecItem `json:"specs"`
}

// BailianKeyItem 是 Key 列表里的一行。
type BailianKeyItem struct {
	KeyId            string             `json:"key_id"`
	Provider         string             `json:"provider"`
	Providers        []string           `json:"providers"`
	Note             string             `json:"note"`
	ApiNote          string             `json:"api_note"`
	Workspace        string             `json:"workspace"`
	Budget           float64            `json:"budget"`
	Used             float64            `json:"used"`
	Remaining        float64            `json:"remaining"`
	Ratio            float64            `json:"ratio"`
	Status           string             `json:"status"`
	Disabled         int                `json:"disabled"`
	HasKey           bool               `json:"has_key"`
	ApiKeyMasked     string             `json:"api_key_masked"`
	AccessIps        []string           `json:"access_ips"`
	AccessibleModels []string           `json:"accessible_models"`
	AuthType         string             `json:"auth_type"`
	AllowAllModels   bool               `json:"allow_all_models"`
	SyncDisabled     bool               `json:"sync_disabled"`
	SyncError        string             `json:"sync_error"`
	CreatedAt        int64              `json:"created_at"`
	Models           []BailianModelItem `json:"models"`
}

// BailianOverview 是「官方 Key 管理」首页数据。
type BailianOverview struct {
	TotalUsed     float64          `json:"total_used"`
	TotalOriginal float64          `json:"total_original"`
	TotalCustomer float64          `json:"total_customer"`
	KeyCount      int              `json:"key_count"`
	Warning       string           `json:"warning"`
	GeneratedAt   string           `json:"generated_at"`
	Cached        bool             `json:"cached"`
	Keys          []BailianKeyItem `json:"keys"`
}

const (
	BailianStatusNormal   = "正常"
	BailianStatusNear     = "接近预算"
	BailianStatusOver     = "已超预算"
	BailianStatusNoBudget = "未设预算"
)

var bailianResolutionPattern = regexp.MustCompile(`([0-9]{3,4}p|4k)`)

// BuildBailianOverview 汇总某个月的官方 Key 消费。
func BuildBailianOverview(month string, force bool) (*BailianOverview, error) {
	month = strings.TrimSpace(month)
	if month == "" {
		month = time.Now().Format("2006-01")
	}
	monthStart, monthEnd, err := bailianMonthRange(month)
	if err != nil {
		return nil, err
	}

	keys, err := model.GetBailianApiKeys()
	if err != nil {
		return nil, err
	}

	tasks, err := model.GetBailianTasksSince(monthStart.Unix(), 0)
	if err != nil {
		return nil, err
	}

	overview := &BailianOverview{
		KeyCount:    len(keys),
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05"),
		Keys:        make([]BailianKeyItem, 0, len(keys)),
	}

	// 先按任务日志聚合到 Key（能精确到 Key 的口径）。
	usageByKey := make(map[string][]*BailianModelItem)
	for index := range tasks {
		task := tasks[index]
		if task.CreatedAt < monthStart.Unix() || task.CreatedAt >= monthEnd.Unix() {
			continue
		}
		usage := model.ParseBailianTaskUsage(task.UsageRaw)
		modelName := strings.TrimSpace(task.Model)
		if modelName == "" {
			modelName = strings.TrimSpace(usage.Model)
		}
		if modelName == "" {
			continue
		}
		appendBailianModelSpec(usageByKey, task.KeyId, modelName, usage)
	}

	// 再尝试从阿里云账单拿到账号级口径。
	billItems, fetchedAt, billErr := GetBailianBill(month, force)
	billTotals := aggregateBailianBill(billItems, keys)

	totalUsed := billTotals.used
	totalOriginal := billTotals.original
	totalCustomer := billTotals.customer
	if billErr != nil || len(billItems) == 0 {
		// 账单不可用时，退化为任务日志口径，并明确提示。
		totalUsed, totalOriginal, totalCustomer = 0, 0, 0
		for _, items := range usageByKey {
			for _, item := range items {
				totalUsed += item.Amount
				totalOriginal += item.Original
				totalCustomer += item.CustomerPrice
			}
		}
		if billErr != nil {
			overview.Warning = "阿里云账单未取到（" + billErr.Error() + "），当前数字来自任务日志，可能少于实际账单。"
		} else {
			overview.Warning = "阿里云账单该账期没有明细，当前数字来自任务日志。"
		}
	} else if !fetchedAt.IsZero() {
		overview.Cached = time.Since(fetchedAt) > time.Second
	}

	overview.TotalUsed = roundBailianAmount(totalUsed)
	overview.TotalOriginal = roundBailianAmount(totalOriginal)
	overview.TotalCustomer = roundBailianAmount(totalCustomer)

	keyIndex := make(map[string]int, len(keys))
	keyItemList := make([]BailianKeyItem, 0, len(keys))
	for _, key := range keys {
		item := buildBailianKeyItem(key)
		models := usageByKey[key.KeyId]
		if billModels, ok := billTotals.byKey[key.KeyId]; ok {
			models = mergeBailianModels(models, billModels)
		}
		item.Models = normalizeBailianModels(models, key)
		item.Used = 0
		for _, m := range item.Models {
			item.Used += m.Amount
		}
		item.Used = roundBailianAmount(item.Used)
		applyBailianBudget(&item)
		keyIndex[key.KeyId] = len(keyItemList)
		keyItemList = append(keyItemList, item)
	}

	// 账单里出现但本地没有对应 Key 的用量单独挂在「未归属」Key 上，避免总额对不上。
	if billTotals.unassigned != nil && len(billTotals.unassigned) > 0 {
		unassigned := BailianKeyItem{
			KeyId:    "__unassigned__",
			Provider: "bailian",
			Note:     "账单里未匹配到 Key 的用量",
			Status:   BailianStatusNoBudget,
			Models:   normalizeBailianModels(billTotals.unassigned, model.BailianApiKey{KeyId: "__unassigned__"}),
		}
		for _, m := range unassigned.Models {
			unassigned.Used += m.Amount
		}
		unassigned.Used = roundBailianAmount(unassigned.Used)
		keyItemList = append(keyItemList, unassigned)
	}

	overview.Keys = keyItemList
	_ = keyIndex
	return overview, nil
}

// bailianMonthRange 返回某账期的起止时间。
func bailianMonthRange(month string) (time.Time, time.Time, error) {
	start, err := time.ParseInLocation("2006-01", month, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("账期格式必须是 YYYY-MM")
	}
	return start, start.AddDate(0, 1, 0), nil
}

func buildBailianKeyItem(key model.BailianApiKey) BailianKeyItem {
	provider := model.NormalizeBailianProvider(key.Provider)
	item := BailianKeyItem{
		KeyId:            key.KeyId,
		Provider:         provider,
		Providers:        []string{provider},
		Note:             key.Note,
		ApiNote:          key.ApiDescription,
		Workspace:        key.WorkspaceName,
		Budget:           roundBailianAmount(key.Budget),
		Disabled:         key.Disabled,
		HasKey:           strings.TrimSpace(key.ApiKey) != "",
		ApiKeyMasked:     model.MaskBailianApiKey(key.ApiKey),
		AccessIps:        []string{},
		AccessibleModels: []string{},
		AuthType:         "Key",
		AllowAllModels:   true,
		SyncDisabled:     key.SyncDisabled,
		SyncError:        key.SyncError,
		CreatedAt:        key.UpdatedTime,
	}
	return item
}

// applyBailianBudget 计算剩余预算、占比与状态。
func applyBailianBudget(item *BailianKeyItem) {
	if item.Budget <= 0 {
		item.Remaining = 0
		item.Ratio = 0
		item.Status = BailianStatusNoBudget
		return
	}
	item.Remaining = roundBailianAmount(item.Budget - item.Used)
	item.Ratio = roundBailianAmount(item.Used / item.Budget * 100)
	switch {
	case item.Ratio >= 100:
		item.Status = BailianStatusOver
	case item.Ratio >= 80:
		item.Status = BailianStatusNear
	default:
		item.Status = BailianStatusNormal
	}
}

func appendBailianModelSpec(target map[string][]*BailianModelItem, keyId, modelName string, usage model.BailianTaskUsage) {
	if keyId == "" {
		return
	}

	amount := 0.0
	if usage.Amount != nil {
		amount = *usage.Amount
	}
	original := 0.0
	if usage.Original != nil {
		original = *usage.Original
	}
	customer := 0.0
	if usage.CustomerPrice != nil {
		customer = *usage.CustomerPrice
	}
	if amount == 0 && original == 0 {
		return
	}

	models := target[keyId]
	var current *BailianModelItem
	for _, item := range models {
		if item.Model == modelName {
			current = item
			break
		}
	}
	if current == nil {
		current = &BailianModelItem{Model: modelName, Specs: make([]BailianSpecItem, 0, 4)}
		models = append(models, current)
	}
	current.Amount += amount
	current.Original += original
	current.CustomerPrice += customer

	direction := "输出"
	usageSeconds := 0.0
	if usage.InputSeconds != nil && *usage.InputSeconds > 0 {
		direction = "输入"
		usageSeconds = *usage.InputSeconds
	}
	if usage.OutputSeconds != nil && *usage.OutputSeconds > 0 {
		if direction == "输入" {
			direction = "输入+输出"
		}
		usageSeconds += *usage.OutputSeconds
	}

	resolution := usage.Resolution
	var spec *BailianSpecItem
	for index := range current.Specs {
		if current.Specs[index].Direction == direction && current.Specs[index].Resolution == resolution {
			spec = &current.Specs[index]
			break
		}
	}
	if spec == nil {
		current.Specs = append(current.Specs, BailianSpecItem{
			Direction:  direction,
			Resolution: resolution,
			UsageUnit:  "秒",
		})
		spec = &current.Specs[len(current.Specs)-1]
	}
	spec.Usage += usageSeconds
	spec.Amount += amount
	if customer > 0 {
		spec.HasCustomerPrice = true
		spec.CustomerPrice += customer
	}
	target[keyId] = models
}

// mergeBailianModels 把账单里的模型明细与任务日志明细合并（账单优先，缺的补上）。
func mergeBailianModels(fromTasks, fromBill []*BailianModelItem) []*BailianModelItem {
	if len(fromBill) == 0 {
		return fromTasks
	}
	if len(fromTasks) == 0 {
		return fromBill
	}
	result := make([]*BailianModelItem, 0, len(fromBill)+len(fromTasks))
	index := make(map[string]*BailianModelItem, len(fromBill))
	for _, item := range fromBill {
		index[item.Model] = item
		result = append(result, item)
	}
	for _, item := range fromTasks {
		if _, ok := index[item.Model]; ok {
			continue
		}
		result = append(result, item)
	}
	return result
}

// normalizeBailianModels 计算折扣、客户价，并做金额取整。
func normalizeBailianModels(models []*BailianModelItem, key model.BailianApiKey) []BailianModelItem {
	discounts := model.ParseBailianModelDiscounts(key.ModelDiscounts)
	result := make([]BailianModelItem, 0, len(models))
	for _, item := range models {
		discount, ok := discounts[item.Model]
		item.HasDiscount = ok
		item.Discount = discount
		if ok {
			item.CustomerPrice = roundBailianAmount(item.Original * discount)
		}
		item.Amount = roundBailianAmount(item.Amount)
		item.Original = roundBailianAmount(item.Original)
		item.CustomerPrice = roundBailianAmount(item.CustomerPrice)
		for index := range item.Specs {
			item.Specs[index].Amount = roundBailianAmount(item.Specs[index].Amount)
			item.Specs[index].CustomerPrice = roundBailianAmount(item.Specs[index].CustomerPrice)
			if ok && item.Specs[index].Amount > 0 {
				item.Specs[index].HasCustomerPrice = true
			}
		}
		result = append(result, *item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Amount == result[j].Amount {
			return result[i].Model < result[j].Model
		}
		return result[i].Amount > result[j].Amount
	})
	return result
}

// bailianBillTotals 是账单聚合结果。
type bailianBillTotals struct {
	used       float64
	original   float64
	customer   float64
	byKey      map[string][]*BailianModelItem
	unassigned []*BailianModelItem
}

// aggregateBailianBill 把账单明细聚合为总额与按 Key 的模型明细。
// 账单条目本身不带 Key 维度，这里用「业务空间名 / Key 备注 / Key ID」做文本匹配；
// 匹配不上的用量统一记入未归属，保证总额与账单一致。
func aggregateBailianBill(items []BailianBillItem, keys []model.BailianApiKey) *bailianBillTotals {
	totals := &bailianBillTotals{byKey: make(map[string][]*BailianModelItem)}
	if len(items) == 0 {
		return totals
	}
	discounts := make(map[string]map[string]float64, len(keys))
	for index := range keys {
		discounts[keys[index].KeyId] = model.ParseBailianModelDiscounts(keys[index].ModelDiscounts)
	}

	for index := range items {
		item := items[index]
		totals.used += item.Amount
		totals.original += item.Original
		if item.Amount == 0 && item.Original == 0 {
			continue
		}

		modelName, direction, resolution, usageUnit := parseBailianBillingItem(item)
		if modelName == "" {
			continue
		}

		keyId := matchBailianKeyForBill(item, keys)
		target := totals.unassigned
		if keyId != "" {
			existing := totals.byKey[keyId]
			if existing == nil {
				existing = make([]*BailianModelItem, 0, 4)
			}
			target = existing
		}

		var current *BailianModelItem
		for _, entry := range target {
			if entry.Model == modelName {
				current = entry
				break
			}
		}
		if current == nil {
			current = &BailianModelItem{Model: modelName, Specs: make([]BailianSpecItem, 0, 4)}
			target = append(target, current)
		}
		current.Amount += item.Amount
		current.Original += item.Original
		current.Specs = append(current.Specs, BailianSpecItem{
			Direction:  direction,
			Resolution: resolution,
			Usage:      item.Usage,
			UsageUnit:  usageUnit,
			Amount:     item.Amount,
		})

		if keyId != "" {
			totals.byKey[keyId] = target
			ratio := discounts[keyId][modelName]
			if ratio > 0 {
				totals.customer += item.Original * ratio
			}
		} else {
			totals.unassigned = target
		}
	}
	for keyId, models := range totals.byKey {
		totals.byKey[keyId] = models
	}
	return totals
}

// parseBailianBillingItem 从账单条目里推断模型、方向、分辨率与用量单位。
func parseBailianBillingItem(item BailianBillItem) (modelName, direction, resolution, usageUnit string) {
	text := strings.TrimSpace(item.BillingItem + " " + item.ProductDetail)
	if text == "" {
		text = strings.TrimSpace(item.InstanceName)
	}
	if text == "" {
		return "", "", "", ""
	}

	if match := bailianResolutionPattern.FindString(strings.ToLower(text)); match != "" {
		resolution = strings.ToUpper(match)
	}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "input") || strings.Contains(text, "输入"):
		direction = "输入"
	case strings.Contains(lower, "output") || strings.Contains(text, "输出"):
		direction = "输出"
	default:
		direction = ""
	}
	usageUnit = item.UsageUnit

	// 模型名一般出现在计费项开头，取第一个分隔符之前的部分。
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '/' || r == ':' || r == '，' || r == '、'
	})
	for _, field := range fields {
		candidate := strings.ToLower(field)
		if bailianResolutionPattern.MatchString(candidate) {
			continue
		}
		if candidate == "input" || candidate == "output" || candidate == "输入" || candidate == "输出" {
			continue
		}
		if candidate == "元" || candidate == "秒" || candidate == "次" || candidate == "张" {
			continue
		}
		if len(candidate) < 2 {
			continue
		}
		return candidate, direction, resolution, usageUnit
	}
	return "", direction, resolution, usageUnit
}

// matchBailianKeyForBill 用业务空间名 / 备注 / Key ID 与账单条目做文本匹配。
func matchBailianKeyForBill(item BailianBillItem, keys []model.BailianApiKey) string {
	haystack := strings.ToLower(strings.Join([]string{
		item.InstanceName, item.InstanceId, item.BillingItem, item.ProductDetail,
	}, " "))
	if strings.TrimSpace(haystack) == "" {
		return ""
	}
	for index := range keys {
		key := keys[index]
		for _, token := range []string{key.WorkspaceName, key.ApiDescription, key.Note, key.KeyId} {
			token = strings.ToLower(strings.TrimSpace(token))
			if len(token) >= 3 && strings.Contains(haystack, token) {
				return key.KeyId
			}
		}
	}
	return ""
}

func roundBailianAmount(value float64) float64 {
	// 保留 4 位小数，避免浮点误差累积。
	scaled := value * 10000
	if scaled < 0 {
		scaled -= 0.5
	} else {
		scaled += 0.5
	}
	return float64(int64(scaled)) / 10000
}
