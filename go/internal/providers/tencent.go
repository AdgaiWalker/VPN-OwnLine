package providers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ErrTencentCredentialsRequired = "TENCENT_CREDENTIALS_REQUIRED"
	ErrTencentAuthFailed          = "TENCENT_AUTH_FAILED"
	ErrTencentAPIFailed           = "TENCENT_API_FAILED"
	ErrTencentUnavailable         = "TENCENT_UNAVAILABLE"
	ErrTencentResponseInvalid     = "TENCENT_RESPONSE_INVALID"
	ErrTencentProductUnsupported  = "TENCENT_PRODUCT_UNSUPPORTED"
)

type tcServiceMeta struct {
	Host    string
	Version string
}

var defaultTCServices = map[string]tcServiceMeta{
	"lighthouse": {Host: "lighthouse.tencentcloudapi.com", Version: "2020-03-24"},
	"cvm":        {Host: "cvm.tencentcloudapi.com", Version: "2017-03-12"},
	"region":     {Host: "region.tencentcloudapi.com", Version: "2022-06-27"},
}

var validRegionRe = regexp.MustCompile(`^[a-z0-9-]{1,48}$`)

// ProviderError is a structured, secret-free error returned by cloud discovery calls.
type ProviderError struct {
	Code    string
	Message string
	Status  int
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// TC3SignResult holds the computed TC3-HMAC-SHA256 authorization headers.
type TC3SignResult struct {
	Authorization string
	Timestamp     string
	Date          string
	Scope         string
	Signature     string
	ContentType   string
	Host          string
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(msg))
	return mac.Sum(nil)
}

// SignTC3 computes Tencent Cloud TC3-HMAC-SHA256 signature headers using Go stdlib only.
func SignTC3(secretID, secretKey, service, host string, body []byte, ts int64) TC3SignResult {
	date := time.Unix(ts, 0).UTC().Format("2006-01-02")
	ct := "application/json; charset=utf-8"
	canonical := fmt.Sprintf(
		"POST\n/\n\ncontent-type:%s\nhost:%s\n\ncontent-type;host\n%s",
		ct,
		host,
		sha256Hex(body),
	)
	scope := fmt.Sprintf("%s/%s/tc3_request", date, service)
	stringToSign := fmt.Sprintf("TC3-HMAC-SHA256\n%d\n%s\n%s", ts, scope, sha256Hex([]byte(canonical)))

	kPrefix := make([]byte, 3+len(secretKey))
	copy(kPrefix, "TC3")
	copy(kPrefix[3:], secretKey)
	secretDate := hmacSHA256(kPrefix, date)
	clear(kPrefix)

	secretService := hmacSHA256(secretDate, service)
	clear(secretDate)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	clear(secretService)
	sigBytes := hmacSHA256(secretSigning, stringToSign)
	clear(secretSigning)

	sig := hex.EncodeToString(sigBytes)
	auth := fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=content-type;host, Signature=%s", secretID, scope, sig)
	return TC3SignResult{
		Authorization: auth,
		Timestamp:     strconv.FormatInt(ts, 10),
		Date:          date,
		Scope:         scope,
		Signature:     sig,
		ContentType:   ct,
		Host:          host,
	}
}

// TencentOptions configures the read-only Tencent Cloud discovery client.
type TencentOptions struct {
	Product    string // "" or "all" | "lighthouse" | "cvm"
	HTTPClient *http.Client
	Endpoints  map[string]string // optional service -> base URL override (e.g. for httptest)
	NowFn      func() time.Time
}

// TencentClient performs read-only Lighthouse and CVM instance discovery.
// Credentials are kept only in memory and can be wiped via Close().
type TencentClient struct {
	mu         sync.Mutex
	secretID   []byte
	secretKey  []byte
	product    string
	httpClient *http.Client
	endpoints  map[string]string
	nowFn      func() time.Time
}

// NewTencentClient constructs a read-only Tencent Cloud provider client.
func NewTencentClient(secretID, secretKey string, opts TencentOptions) (*TencentClient, error) {
	sid := strings.TrimSpace(secretID)
	skey := strings.TrimSpace(secretKey)
	if sid == "" || skey == "" || len(sid) > 256 || len(skey) > 256 {
		return nil, &ProviderError{
			Code:    ErrTencentCredentialsRequired,
			Message: "valid Tencent Cloud SecretId and SecretKey are required",
			Status:  400,
		}
	}
	prod := strings.ToLower(strings.TrimSpace(opts.Product))
	if prod == "" {
		prod = "all"
	}
	if prod != "all" && prod != "lighthouse" && prod != "cvm" {
		return nil, &ProviderError{
			Code:    ErrTencentProductUnsupported,
			Message: "unsupported Tencent Cloud product filter",
			Status:  400,
		}
	}

	cli := opts.HTTPClient
	if cli == nil {
		cli = &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	eps := make(map[string]string, len(opts.Endpoints))
	for k, v := range opts.Endpoints {
		eps[k] = strings.TrimRight(strings.TrimSpace(v), "/")
	}

	return &TencentClient{
		secretID:   []byte(sid),
		secretKey:  []byte(skey),
		product:    prod,
		httpClient: cli,
		endpoints:  eps,
		nowFn:      nowFn,
	}, nil
}

// Close zeroizes in-memory credentials.
func (c *TencentClient) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.secretID)
	clear(c.secretKey)
	c.secretID = nil
	c.secretKey = nil
}

func (c *TencentClient) Name() string {
	return "tencent"
}

func (c *TencentClient) credentialsSnapshot() (string, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.secretID) == 0 || len(c.secretKey) == 0 {
		return "", "", &ProviderError{
			Code:    ErrTencentCredentialsRequired,
			Message: "Tencent Cloud credentials have been cleared",
			Status:  400,
		}
	}
	return string(c.secretID), string(c.secretKey), nil
}

type tcAPIError struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

func (c *TencentClient) call(ctx context.Context, service, action, region string, payload any) (map[string]json.RawMessage, error) {
	meta, ok := defaultTCServices[service]
	if !ok {
		return nil, &ProviderError{Code: ErrTencentAPIFailed, Message: "unknown Tencent API service", Status: 400}
	}
	sid, skey, err := c.credentialsSnapshot()
	if err != nil {
		return nil, err
	}

	if payload == nil {
		payload = map[string]any{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &ProviderError{Code: ErrTencentAPIFailed, Message: "failed to encode request payload", Status: 400}
	}

	targetURL := "https://" + meta.Host + "/"
	signHost := meta.Host
	if custom, ok := c.endpoints[service]; ok && custom != "" {
		targetURL = custom + "/"
		if u, err := url.Parse(custom); err == nil && u.Host != "" {
			signHost = u.Host
		}
	}

	ts := c.nowFn().UTC().Unix()
	signed := SignTC3(sid, skey, service, signHost, body, ts)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, &ProviderError{Code: ErrTencentUnavailable, Message: "failed to construct Tencent API request", Status: 502}
	}
	req.Host = signHost
	req.Header.Set("Authorization", signed.Authorization)
	req.Header.Set("Content-Type", signed.ContentType)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", meta.Version)
	req.Header.Set("X-TC-Timestamp", signed.Timestamp)
	if region != "" {
		req.Header.Set("X-TC-Region", region)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, &ProviderError{Code: ErrTencentUnavailable, Message: "unable to reach Tencent Cloud API", Status: 502}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, &ProviderError{Code: ErrTencentUnavailable, Message: "failed to read Tencent Cloud API response", Status: 502}
	}

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, &ProviderError{Code: ErrTencentAuthFailed, Message: "Tencent Cloud API authentication rejected", Status: 403}
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, &ProviderError{Code: ErrTencentUnavailable, Message: "Tencent Cloud API temporarily unavailable", Status: 502}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &ProviderError{Code: ErrTencentAPIFailed, Message: "Tencent Cloud API returned non-2xx status", Status: 502}
	}

	var envelope struct {
		Response map[string]json.RawMessage `json:"Response"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Response == nil {
		return nil, &ProviderError{Code: ErrTencentResponseInvalid, Message: "invalid Tencent Cloud API JSON response", Status: 502}
	}

	if errRaw, hasErr := envelope.Response["Error"]; hasErr && len(errRaw) > 0 && string(errRaw) != "null" {
		var apiErr tcAPIError
		_ = json.Unmarshal(errRaw, &apiErr)
		if strings.HasPrefix(apiErr.Code, "AuthFailure") || strings.HasPrefix(apiErr.Code, "UnauthorizedOperation") {
			return nil, &ProviderError{
				Code:    ErrTencentAuthFailed,
				Message: "Tencent Cloud credentials invalid or lacking read-only permissions",
				Status:  403,
			}
		}
		return nil, &ProviderError{
			Code:    ErrTencentAPIFailed,
			Message: "Tencent Cloud API request failed",
			Status:  502,
		}
	}
	return envelope.Response, nil
}

type tcRegionEntry struct {
	Region      string `json:"Region"`
	RegionName  string `json:"RegionName"`
	RegionState string `json:"RegionState"`
}

func firstPublicIPv4(ips []string) string {
	for _, cand := range ips {
		ip := net.ParseIP(strings.TrimSpace(cand))
		if ip == nil {
			continue
		}
		v4 := ip.To4()
		if v4 == nil {
			continue
		}
		if v4.IsPrivate() || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() || v4.IsUnspecified() || v4.IsMulticast() {
			continue
		}
		return v4.String()
	}
	return ""
}

func (c *TencentClient) discoverProduct(ctx context.Context, product string) ([]DiscoveredInstance, error) {
	var regResp map[string]json.RawMessage
	var err error
	if product == "cvm" {
		regResp, err = c.call(ctx, "region", "DescribeRegions", "", map[string]any{"Product": "cvm"})
		if err != nil {
			// Preserve auth errors immediately; fall back to cvm service otherwise.
			if pe, ok := err.(*ProviderError); ok && pe.Code == ErrTencentAuthFailed {
				return nil, err
			}
			regResp, err = c.call(ctx, "cvm", "DescribeRegions", "", map[string]any{})
		}
	} else {
		regResp, err = c.call(ctx, "lighthouse", "DescribeRegions", "ap-singapore", map[string]any{})
	}
	if err != nil {
		return nil, err
	}

	var regions []tcRegionEntry
	if err := json.Unmarshal(regResp["RegionSet"], &regions); err != nil || len(regions) > 64 {
		return nil, &ProviderError{Code: ErrTencentResponseInvalid, Message: "invalid Tencent Cloud region list", Status: 502}
	}
	availRegions := make([]tcRegionEntry, 0, len(regions))
	for _, r := range regions {
		if !validRegionRe.MatchString(r.Region) {
			return nil, &ProviderError{Code: ErrTencentResponseInvalid, Message: "invalid Tencent Cloud region identifier", Status: 502}
		}
		if r.RegionState != "" && !strings.EqualFold(r.RegionState, "AVAILABLE") {
			continue
		}
		availRegions = append(availRegions, r)
	}

	const maxConcurrentRegions = 6
	sem := make(chan struct{}, maxConcurrentRegions)
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		instances []DiscoveredInstance
		authErr   *ProviderError
	)

	for _, r := range availRegions {
		reg := r.Region
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			var regInstances []DiscoveredInstance
			for page := 0; page < 20; page++ {
				if ctx.Err() != nil {
					break
				}
				body, err := c.call(ctx, product, "DescribeInstances", reg, map[string]any{
					"Limit":  50,
					"Offset": page * 50,
				})
				if err != nil {
					if pe, ok := err.(*ProviderError); ok && pe.Code == ErrTencentAuthFailed {
						mu.Lock()
						if authErr == nil {
							authErr = pe
						}
						mu.Unlock()
					}
					break
				}
				var rawSet []struct {
					InstanceId        string   `json:"InstanceId"`
					InstanceName      string   `json:"InstanceName"`
					PublicAddresses   []string `json:"PublicAddresses"`
					PublicIpAddresses []string `json:"PublicIpAddresses"`
				}
				if err := json.Unmarshal(body["InstanceSet"], &rawSet); err != nil {
					break
				}
				for _, inst := range rawSet {
					var pubIP string
					if product == "lighthouse" {
						pubIP = firstPublicIPv4(inst.PublicAddresses)
					} else {
						pubIP = firstPublicIPv4(inst.PublicIpAddresses)
					}
					if pubIP == "" {
						continue
					}
					name := strings.TrimSpace(inst.InstanceName)
					if name == "" {
						name = inst.InstanceId
					}
					regInstances = append(regInstances, DiscoveredInstance{
						ID:       inst.InstanceId,
						Name:     name,
						PublicIP: pubIP,
						Region:   reg,
						Product:  product,
					})
				}
				var total int
				_ = json.Unmarshal(body["TotalCount"], &total)
				if len(rawSet) == 0 || (total > 0 && page*50+len(rawSet) >= total) || len(rawSet) < 50 {
					break
				}
			}
			if len(regInstances) > 0 {
				mu.Lock()
				instances = append(instances, regInstances...)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if authErr != nil {
		return nil, authErr
	}
	sort.Slice(instances, func(i, j int) bool {
		if instances[i].Product != instances[j].Product {
			return instances[i].Product < instances[j].Product
		}
		if instances[i].Region != instances[j].Region {
			return instances[i].Region < instances[j].Region
		}
		return instances[i].ID < instances[j].ID
	})
	return instances, nil
}

// ListInstances discovers public IPv4 instances across Tencent Lighthouse and/or CVM.
func (c *TencentClient) ListInstances(ctx context.Context) ([]DiscoveredInstance, error) {
	products := []string{"lighthouse", "cvm"}
	if c.product == "lighthouse" || c.product == "cvm" {
		products = []string{c.product}
	}

	var all []DiscoveredInstance
	var lastErr error
	var authErr *ProviderError
	errCount := 0

	for _, prod := range products {
		found, err := c.discoverProduct(ctx, prod)
		if err != nil {
			errCount++
			lastErr = err
			if pe, ok := err.(*ProviderError); ok && pe.Code == ErrTencentAuthFailed {
				authErr = pe
			}
			continue
		}
		all = append(all, found...)
	}

	if errCount == len(products) {
		if authErr != nil {
			return nil, authErr
		}
		return nil, lastErr
	}
	if all == nil {
		all = []DiscoveredInstance{}
	}
	return all, nil
}


// DescribeTrafficAndServers queries Tencent Cloud Lighthouse instances and their monthly traffic packages.
// It returns a usage map keyed by public IP matching usage.json schema and a servers slice matching servers.json.
func (c *TencentClient) DescribeTrafficAndServers(ctx context.Context) (map[string]map[string]any, []map[string]any, error) {
	instances, err := c.ListInstances(ctx)
	if err != nil {
		return nil, nil, err
	}
	usage := make(map[string]map[string]any)
	servers := make([]map[string]any, 0, len(instances))

	byRegion := map[string][]DiscoveredInstance{}
	for _, inst := range instances {
		servers = append(servers, map[string]any{
			"name":     inst.Name,
			"ip":       inst.PublicIP,
			"id":       inst.ID,
			"state":    "RUNNING",
			"region":   inst.Region,
			"regionId": inst.Region,
			"provider": "tencent",
		})
		if inst.Product == "lighthouse" && inst.ID != "" && inst.Region != "" {
			byRegion[inst.Region] = append(byRegion[inst.Region], inst)
		}
	}

	const bytesPerGB = 1073741824.0
	for region, list := range byRegion {
		ids := make([]string, 0, len(list))
		idToInst := make(map[string]DiscoveredInstance, len(list))
		for _, inst := range list {
			ids = append(ids, inst.ID)
			idToInst[inst.ID] = inst
		}
		body, cerr := c.call(ctx, "lighthouse", "DescribeInstancesTrafficPackages", region, map[string]any{
			"InstanceIds": ids,
			"Limit":       100,
		})
		if cerr != nil {
			continue
		}
		var pkgSet []struct {
			InstanceID        string `json:"InstanceId"`
			TrafficPackageSet []struct {
				TrafficUsed           int64  `json:"TrafficUsed"`
				TrafficPackageTotal   int64  `json:"TrafficPackageTotal"`
				TrafficOverflow       int64  `json:"TrafficOverflow"`
				StartTime             string `json:"StartTime"`
				EndTime               string `json:"EndTime"`
				TrafficPackageRemaining int64 `json:"TrafficPackageRemaining"`
			} `json:"TrafficPackageSet"`
		}
		if raw, ok := body["InstanceTrafficPackageSet"]; ok {
			_ = json.Unmarshal(raw, &pkgSet)
		}
		for _, item := range pkgSet {
			inst, ok := idToInst[item.InstanceID]
			if !ok || inst.PublicIP == "" || len(item.TrafficPackageSet) == 0 {
				continue
			}
			pkg := item.TrafficPackageSet[0]
			usedGB := float64(pkg.TrafficUsed) / bytesPerGB
			totalGB := float64(pkg.TrafficPackageTotal) / bytesPerGB
			overflowGB := float64(pkg.TrafficOverflow) / bytesPerGB
			startDate := pkg.StartTime
			if len(startDate) >= 10 {
				startDate = startDate[:10]
			}
			endDate := pkg.EndTime
			if len(endDate) >= 10 {
				endDate = endDate[:10]
			}
			usage[inst.PublicIP] = map[string]any{
				"used":     float64(int64(usedGB*100+0.5)) / 100.0,
				"total":    float64(int64(totalGB*100+0.5)) / 100.0,
				"start":    startDate,
				"end":      endDate,
				"overflow": float64(int64(overflowGB*100+0.5)) / 100.0,
				"region":   region,
				"source":   "cloud_api",
			}
		}
	}
	return usage, servers, nil
}

// ResetLighthousePassword resets the login password of a Tencent Cloud Lighthouse instance.
func (c *TencentClient) ResetLighthousePassword(ctx context.Context, region, instanceID, password string) error {
	region = strings.TrimSpace(region)
	instanceID = strings.TrimSpace(instanceID)
	if !validRegionRe.MatchString(region) || instanceID == "" || strings.TrimSpace(password) == "" {
		return &ProviderError{Code: ErrTencentAPIFailed, Message: "region, instance_id, and password are required", Status: 400}
	}
	_, err := c.call(ctx, "lighthouse", "ResetInstancesPassword", region, map[string]any{
		"InstanceIds": []string{instanceID},
		"Password":    password,
		"UserName":    "root",
	})
	return err
}
