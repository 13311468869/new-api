package service

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// 官方 Key 账单配置在 options 表里的键名，与既有线上数据保持一致。
const (
	BailianAccessKeyIdOption     = "BailianAccessKeyId"
	BailianAccessKeySecretOption = "BailianAccessKeySecret"
)

const (
	bssEndpoint      = "https://business.aliyuncs.com/"
	bssVersion       = "2017-12-14"
	bssBillAction    = "DescribeInstanceBill"
	bssProductCode   = ""
	bssPageSize      = 300
	bssMaxPages      = 200
	billCacheTTL     = 10 * time.Minute
	billRequestLimit = 30 * time.Second
)

// BailianCredentials 是阿里云账单查询用的 AccessKey 对。
type BailianCredentials struct {
	AccessKeyId     string `json:"access_key_id"`
	AccessKeySecret string `json:"access_key_secret"`
}

// LoadBailianCredentials 从 options 表读取账单 AK/SK。
func LoadBailianCredentials() BailianCredentials {
	return BailianCredentials{
		AccessKeyId:     strings.TrimSpace(common.OptionMap[BailianAccessKeyIdOption]),
		AccessKeySecret: strings.TrimSpace(common.OptionMap[BailianAccessKeySecretOption]),
	}
}

// SaveBailianCredentials 把账单 AK/SK 写回 options 表。
func SaveBailianCredentials(creds BailianCredentials) error {
	creds.AccessKeyId = strings.TrimSpace(creds.AccessKeyId)
	creds.AccessKeySecret = strings.TrimSpace(creds.AccessKeySecret)
	if err := model.UpdateOption(BailianAccessKeyIdOption, creds.AccessKeyId); err != nil {
		return err
	}
	return model.UpdateOption(BailianAccessKeySecretOption, creds.AccessKeySecret)
}

// BailianBillItem 是账单明细里的一条计费项。
type BailianBillItem struct {
	InstanceId    string  `json:"instance_id"`
	InstanceName  string  `json:"instance_name"`
	BillingItem   string  `json:"billing_item"`   // 计费项名称（含模型/规格信息）
	ProductDetail string  `json:"product_detail"` // 商品详情（补充描述）
	ProductCode   string  `json:"product_code"`
	Usage         float64 `json:"usage"`
	UsageUnit     string  `json:"usage_unit"`
	ListPrice     float64 `json:"list_price"`
	Original      float64 `json:"original"` // 官方原价 PretaxGrossAmount
	Amount        float64 `json:"amount"`   // 实付金额 PretaxAmount
	Raw           any     `json:"-"`        // 原始条目，便于排查口径
}

// billingCache 缓存某个月的账单明细，避免每次刷新都打阿里云接口。
type billingCacheEntry struct {
	items       []BailianBillItem
	fetchedAt   time.Time
	credentials string
	err         error
}

var (
	billingCacheMu sync.Mutex
	billingCache   = make(map[string]*billingCacheEntry)
)

// InvalidateBailianBillCache 清空账单缓存（刷新账单、改 AK 时调用）。
func InvalidateBailianBillCache() {
	billingCacheMu.Lock()
	defer billingCacheMu.Unlock()
	billingCache = make(map[string]*billingCacheEntry)
}

func credentialsFingerprint(creds BailianCredentials) string {
	if creds.AccessKeyId == "" {
		return ""
	}
	sum := sha1.Sum([]byte(creds.AccessKeyId + "|" + creds.AccessKeySecret))
	return fmt.Sprintf("%x", sum[:8])
}

// GetBailianBill 返回某账期（YYYY-MM）的账单明细，最多缓存 10 分钟。
func GetBailianBill(month string, force bool) ([]BailianBillItem, time.Time, error) {
	month = strings.TrimSpace(month)
	if month == "" {
		month = time.Now().Format("2006-01")
	}
	creds := LoadBailianCredentials()
	fingerprint := credentialsFingerprint(creds)

	billingCacheMu.Lock()
	if !force {
		if entry, ok := billingCache[month]; ok {
			if entry.credentials == fingerprint && time.Since(entry.fetchedAt) < billCacheTTL {
				items, fetchedAt, err := entry.items, entry.fetchedAt, entry.err
				billingCacheMu.Unlock()
				return items, fetchedAt, err
			}
		}
	}
	billingCacheMu.Unlock()

	items, err := fetchBailianBill(creds, month)
	now := time.Now()

	billingCacheMu.Lock()
	billingCache[month] = &billingCacheEntry{items: items, fetchedAt: now, credentials: fingerprint, err: err}
	billingCacheMu.Unlock()
	return items, now, err
}

// fetchBailianBill 拉取某账期的全部计费项明细。
func fetchBailianBill(creds BailianCredentials, month string) ([]BailianBillItem, error) {
	if creds.AccessKeyId == "" || creds.AccessKeySecret == "" {
		return nil, errors.New("未配置阿里云 AccessKey，请先在「阿里云 AK 设置」里填写")
	}
	client := &bssClient{creds: creds}
	items := make([]BailianBillItem, 0, 256)
	nextToken := ""
	for page := 0; page < bssMaxPages; page++ {
		params := map[string]string{
			"BillingCycle": month,
			"MaxResults":   strconv.Itoa(bssPageSize),
		}
		if bssProductCode != "" {
			params["ProductCode"] = bssProductCode
		}
		if nextToken != "" {
			params["NextToken"] = nextToken
		}
		body, err := client.call(bssBillAction, params)
		if err != nil {
			return items, err
		}
		pageItems, token, err := parseInstanceBillBody(body)
		if err != nil {
			return items, err
		}
		items = append(items, pageItems...)
		if token == "" || len(pageItems) == 0 {
			break
		}
		nextToken = token
	}
	return items, nil
}

// parseInstanceBillBody 解析 DescribeInstanceBill 的一页结果。
func parseInstanceBillBody(body map[string]any) ([]BailianBillItem, string, error) {
	data, _ := body["Data"].(map[string]any)
	if data == nil {
		if code, _ := body["Code"].(string); code != "" && code != "200" {
			return nil, "", fmt.Errorf("阿里云账单接口返回错误 %s: %v", code, body["Message"])
		}
		return nil, "", nil
	}
	nextToken, _ := data["NextToken"].(string)
	rawItems, _ := data["Items"].([]any)
	items := make([]BailianBillItem, 0, len(rawItems))
	for _, raw := range rawItems {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		item := BailianBillItem{
			InstanceId:    pickString(entry, "InstanceID", "InstanceId", "instance_id"),
			InstanceName:  pickString(entry, "InstanceName", "InstanceNickName", "instance_name"),
			BillingItem:   pickString(entry, "BillingItem", "Item", "BillingItemCode", "billing_item"),
			ProductDetail: pickString(entry, "ProductDetail", "ProductName", "CommodityCode", "product_detail"),
			ProductCode:   pickString(entry, "ProductCode", "product_code"),
			UsageUnit:     pickString(entry, "UsageUnit", "ListPriceUnit", "usage_unit"),
			Usage:         pickFloat(entry, "Usage", "usage"),
			ListPrice:     pickFloat(entry, "ListPrice", "list_price"),
			Original:      pickFloat(entry, "PretaxGrossAmount", "OriginalAmount", "original"),
			Amount:        pickFloat(entry, "PretaxAmount", "PaymentAmount", "amount"),
			Raw:           entry,
		}
		if item.Amount == 0 {
			item.Amount = pickFloat(entry, "DeductedByCoupons", "PretaxAmountLocal")
		}
		items = append(items, item)
	}
	return items, nextToken, nil
}

func pickString(entry map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := entry[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func pickFloat(entry map[string]any, keys ...string) float64 {
	for _, key := range keys {
		v, ok := entry[key]
		if !ok {
			continue
		}
		switch value := v.(type) {
		case float64:
			return value
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				return f
			}
		}
	}
	return 0
}

// bssClient 是阿里云 BSS OpenAPI 的最小客户端（RPC 风格签名）。
type bssClient struct {
	creds  BailianCredentials
	client *http.Client
}

func (c *bssClient) httpClient() *http.Client {
	if c.client != nil {
		return c.client
	}
	return &http.Client{Timeout: billRequestLimit}
}

func (c *bssClient) call(action string, extra map[string]string) (map[string]any, error) {
	params := map[string]string{
		"AccessKeyId":      c.creds.AccessKeyId,
		"Action":           action,
		"Format":           "JSON",
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureVersion": "1.0",
		"SignatureNonce":   randomNonce(),
		"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":          bssVersion,
	}
	for key, value := range extra {
		if strings.TrimSpace(value) != "" {
			params[key] = value
		}
	}
	params["Signature"] = signRPC(params, c.creds.AccessKeySecret)

	query := encodeParams(params)
	req, err := http.NewRequest(http.MethodGet, bssEndpoint+"?"+query, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("阿里云账单接口 HTTP %d: %s", resp.StatusCode, truncateForLog(string(raw)))
	}
	var body map[string]any
	if err := common.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("阿里云账单接口返回非法 JSON: %v", err)
	}
	return body, nil
}

func truncateForLog(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

// signRPC 计算 RPC 风格签名。
func signRPC(params map[string]string, secret string) string {
	canonical := canonicalQuery(params)
	stringToSign := "GET&" + percentEncode("/") + "&" + percentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func canonicalQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		if key == "Signature" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	for index, key := range keys {
		if index > 0 {
			builder.WriteString("&")
		}
		builder.WriteString(percentEncode(key))
		builder.WriteString("=")
		builder.WriteString(percentEncode(params[key]))
	}
	return builder.String()
}

func encodeParams(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	for index, key := range keys {
		if index > 0 {
			builder.WriteString("&")
		}
		builder.WriteString(percentEncode(key))
		builder.WriteString("=")
		builder.WriteString(percentEncode(params[key]))
	}
	return builder.String()
}

// percentEncode 按阿里云 RPC 签名要求做 URL 编码（空格为 %20，* 为 %2A，~ 不编码）。
func percentEncode(value string) string {
	encoded := url.QueryEscape(value)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

func randomNonce() string {
	// 用纳秒 + 随机数组合，保证同一毫秒内也不重复。
	return fmt.Sprintf("%d-%04d", time.Now().UnixNano(), rand.Intn(90000)+10000)
}
