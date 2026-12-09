package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSignTC3Deterministic(t *testing.T) {
	body := []byte(`{"Limit":50,"Offset":0}`)
	res1 := SignTC3("AKIDTEST123456", "SECRETKEYTEST999", "lighthouse", "lighthouse.tencentcloudapi.com", body, 1700000000)
	res2 := SignTC3("AKIDTEST123456", "SECRETKEYTEST999", "lighthouse", "lighthouse.tencentcloudapi.com", body, 1700000000)

	if res1.Signature == "" || res1.Signature != res2.Signature {
		t.Fatalf("expected deterministic non-empty signature, got %q vs %q", res1.Signature, res2.Signature)
	}
	if res1.Date != "2023-11-14" {
		t.Fatalf("expected UTC date 2023-11-14, got %q", res1.Date)
	}
	if res1.Scope != "2023-11-14/lighthouse/tc3_request" {
		t.Fatalf("unexpected scope: %q", res1.Scope)
	}
	if !strings.HasPrefix(res1.Authorization, "TC3-HMAC-SHA256 Credential=AKIDTEST123456/2023-11-14/lighthouse/tc3_request, SignedHeaders=content-type;host, Signature=") {
		t.Fatalf("unexpected authorization header: %q", res1.Authorization)
	}
	if strings.Contains(res1.Authorization, "SECRETKEYTEST999") {
		t.Fatalf("secret key leaked in authorization header")
	}
}

func TestTencentClientDiscoverLighthouseAndCVMOffline(t *testing.T) {
	var mu sync.Mutex
	var actions []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=AKID_TEST_0001/") {
			t.Errorf("missing TC3 authorization header: %q", auth)
		}
		action := r.Header.Get("X-TC-Action")
		version := r.Header.Get("X-TC-Version")
		region := r.Header.Get("X-TC-Region")
		rawBody, _ := io.ReadAll(r.Body)

		mu.Lock()
		actions = append(actions, version+":"+action+":"+region)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case action == "DescribeRegions" && version == "2020-03-24":
			_, _ = w.Write([]byte(`{"Response":{"RegionSet":[{"Region":"ap-singapore","RegionName":"新加坡"}]}}`))
		case action == "DescribeInstances" && version == "2020-03-24":
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":2,"InstanceSet":[
				{"InstanceId":"lhins-001","InstanceName":"sg-edge","PublicAddresses":["10.0.0.5","203.0.113.10"]},
				{"InstanceId":"lhins-priv","InstanceName":"private-only","PublicAddresses":["192.168.1.2"]}
			]}}`))
		case action == "DescribeRegions" && version == "2022-06-27":
			if !strings.Contains(string(rawBody), `"Product":"cvm"`) {
				t.Errorf("expected Product=cvm in region query, got %s", rawBody)
			}
			_, _ = w.Write([]byte(`{"Response":{"RegionSet":[{"Region":"ap-tokyo","RegionName":"东京"}]}}`))
		case action == "DescribeInstances" && version == "2017-03-12":
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":1,"InstanceSet":[
				{"InstanceId":"ins-cvm-1","InstanceName":"jp-relay","PublicIpAddresses":["198.51.100.25"]}
			]}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InvalidAction","Message":"unknown"}}}`))
		}
	}))
	defer srv.Close()

	cli, err := NewTencentClient("AKID_TEST_0001", "SECRET_KEY_DO_NOT_LEAK", TencentOptions{
		Product:    "all",
		HTTPClient: srv.Client(),
		Endpoints: map[string]string{
			"lighthouse": srv.URL,
			"cvm":        srv.URL,
			"region":     srv.URL,
		},
		NowFn: func() time.Time { return time.Unix(1700000000, 0).UTC() },
	})
	if err != nil {
		t.Fatalf("NewTencentClient failed: %v", err)
	}
	defer cli.Close()

	var _ CloudProvider = cli
	if cli.Name() != "tencent" {
		t.Fatalf("unexpected provider name: %s", cli.Name())
	}

	got, err := cli.ListInstances(context.Background())
	if err != nil {
		t.Fatalf("ListInstances failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 public instances, got %d: %+v", len(got), got)
	}
	if got[0].ID != "lhins-001" || got[0].PublicIP != "203.0.113.10" || got[0].Product != "lighthouse" {
		t.Fatalf("unexpected lighthouse instance: %+v", got[0])
	}
	if got[1].ID != "ins-cvm-1" || got[1].PublicIP != "198.51.100.25" || got[1].Product != "cvm" {
		t.Fatalf("unexpected cvm instance: %+v", got[1])
	}

	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "SECRET_KEY_DO_NOT_LEAK") || strings.Contains(string(raw), "AKID_TEST_0001") {
		t.Fatalf("credentials leaked in discovered instances output")
	}

	// After Close(), credentials must be wiped and calls must fail with TENCENT_CREDENTIALS_REQUIRED.
	cli.Close()
	_, err = cli.ListInstances(context.Background())
	if err == nil {
		t.Fatalf("expected error after Close()")
	}
	pe, ok := err.(*ProviderError)
	if !ok || pe.Code != ErrTencentCredentialsRequired {
		t.Fatalf("expected ProviderError %s, got %v", ErrTencentCredentialsRequired, err)
	}
}

func TestTencentClientAuthFailureNeverEchoesSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"AuthFailure.SignatureFailure","Message":"signature mismatch"}}}`))
	}))
	defer srv.Close()

	secretID := "AKID_SUPER_SECRET_ID"
	secretKey := "SUPER_SECRET_KEY_VALUE"
	cli, err := NewTencentClient(secretID, secretKey, TencentOptions{
		Product:    "lighthouse",
		HTTPClient: srv.Client(),
		Endpoints:  map[string]string{"lighthouse": srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	_, err = cli.ListInstances(context.Background())
	if err == nil {
		t.Fatalf("expected auth failure error")
	}
	pe, ok := err.(*ProviderError)
	if !ok || pe.Code != ErrTencentAuthFailed {
		t.Fatalf("expected %s, got %v", ErrTencentAuthFailed, err)
	}
	if strings.Contains(err.Error(), secretID) || strings.Contains(err.Error(), secretKey) {
		t.Fatalf("credentials leaked in error message: %s", err.Error())
	}
}

func TestTencentClientHTTP429AndUnavailableRegionFiltered(t *testing.T) {
	t.Run("http 429 maps to unavailable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"Response":{}}`))
		}))
		defer srv.Close()

		cli, err := NewTencentClient("AKID_429", "SECRET_429", TencentOptions{
			Product:    "lighthouse",
			HTTPClient: srv.Client(),
			Endpoints:  map[string]string{"lighthouse": srv.URL},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cli.Close()

		_, err = cli.ListInstances(context.Background())
		if err == nil {
			t.Fatalf("expected error on HTTP 429")
		}
		pe, ok := err.(*ProviderError)
		if !ok || pe.Code != ErrTencentUnavailable {
			t.Fatalf("expected %s, got %v", ErrTencentUnavailable, err)
		}
	})

	t.Run("UNAVAILABLE region is skipped", func(t *testing.T) {
		var queriedRegions []string
		var mu sync.Mutex
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			action := r.Header.Get("X-TC-Action")
			region := r.Header.Get("X-TC-Region")
			w.Header().Set("Content-Type", "application/json")
			if action == "DescribeRegions" {
				_, _ = w.Write([]byte(`{"Response":{"RegionSet":[
					{"Region":"ap-singapore","RegionName":"新加坡","RegionState":"AVAILABLE"},
					{"Region":"ap-offline","RegionName":"下线区","RegionState":"UNAVAILABLE"}
				]}}`))
				return
			}
			mu.Lock()
			queriedRegions = append(queriedRegions, region)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":0,"InstanceSet":[]}}`))
		}))
		defer srv.Close()

		cli, err := NewTencentClient("AKID_REG", "SECRET_REG", TencentOptions{
			Product:    "lighthouse",
			HTTPClient: srv.Client(),
			Endpoints:  map[string]string{"lighthouse": srv.URL},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cli.Close()

		if _, err := cli.ListInstances(context.Background()); err != nil {
			t.Fatalf("ListInstances failed: %v", err)
		}
		if len(queriedRegions) != 1 || queriedRegions[0] != "ap-singapore" {
			t.Fatalf("expected only ap-singapore queried, got %v", queriedRegions)
		}
	})
}
