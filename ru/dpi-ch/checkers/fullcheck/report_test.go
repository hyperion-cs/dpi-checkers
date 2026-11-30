package fullcheck

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/cidrwhitelist"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/whoami"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	yaml "go.yaml.in/yaml/v3"
)

func TestImportFormats(t *testing.T) {
	want := ReportDto{
		Version: 1,
		Whoami: &WhoamiDto{
			Status: StatusDto{Code: "OK", Msg: "Ok", Reason: "NONE"},
			Ip:     "192.0.2.17", Subnet: "192.0.2.0/24", Asn: "AS64496",
			Org: "Example Network", Location: "ZZ", TtlbMs: 42,
		},
		Dns: &DnsDto{
			Plain: &DnsReportDto{
				Status:    StatusDto{Code: "OK", Msg: "Ok", Reason: "NONE"},
				Providers: map[string][]StatusDto{"saved resolver": {{Code: "OK", Msg: "Ok", Reason: "NONE"}}},
			},
			Doh: &DnsReportDto{
				Providers: map[string][]StatusDto{"future resolver": {{Code: "FUTURE_CODE", Msg: "saved explanation", Reason: "FUTURE_REASON"}}},
			},
		},
		Webhost: map[string]WebhostDto{"saved section": {
			FarmTimeout: true,
			Items: []WebhostItemDto{{
				Group: "example", IP: "198.51.100.7", Prefix: "198.51.100.0/24",
				Alive: StatusDto{Code: "OK", Msg: "Ok", Reason: "NONE"},
			}},
		}},
	}
	jsonRaw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	yamlRaw, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		raw  []byte
	}{
		{"json.yml", jsonRaw},
		{"yaml.json", yamlRaw},
		{"json-without-extension", jsonRaw},
		{"yaml-without-extension", yamlRaw},
		{"json-bom", append([]byte{0xef, 0xbb, 0xbf}, jsonRaw...)},
		{"yaml-bom", append([]byte{0xef, 0xbb, 0xbf}, yamlRaw...)},
		{"json-future", append(append([]byte{}, jsonRaw[:len(jsonRaw)-1]...), []byte(",\"FutureField\":{\"value\":42}}")...)},
		{"yaml-future", append(append([]byte{}, yamlRaw...), []byte("\nfuturefield:\n  value: 42\n")...)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), tt.name)
			if err := os.WriteFile(file, tt.raw, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := Import(file)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*got, want) {
				t.Fatalf("got %#v, want %#v", *got, want)
			}
		})
	}
}

func TestStatusConversions(t *testing.T) {
	for _, pair := range []struct {
		tcp, tls error
	}{
		{inetutil.ErrTcpReadTimeout, inetutil.ErrTlsHandshakeTimeout},
		{inetutil.ErrTcpWriteTimeout, inetutil.ErrTlsHandshakeFail},
	} {
		item := WebhostItem(webhost.Item{Result: webhost.SingleResult{
			Tcp1620: pair.tcp, Siberian: pair.tls,
		}})
		if item.Tcp1620.Code != "DETECTED" || item.Siberian.Code != "DETECTED" ||
			ErrorFromReason(item.Tcp1620.Reason) != pair.tcp || ErrorFromReason(item.Siberian.Reason) != pair.tls ||
			len(item.Siberian.Details) != 0 {
			t.Fatalf("lost Webhost causes: %+v, %+v", item.Tcp1620, item.Siberian)
		}
	}
	for _, tt := range []struct {
		status StatusDto
		want   StatusDto
		err    error
	}{
		{whoamiDto(whoami.Result{}, nil).Status, StatusDto{Code: "OK", Msg: "Ok", Reason: "NONE"}, nil},
		{whoamiDto(whoami.Result{}, errors.New("fullcheck: local failure")).Status,
			StatusDto{Code: "ERR", Msg: "fullcheck: local failure", Reason: "UNKNOWN"}, ErrUnknownReason},
		{webhostAliveStatus(webhost.ErrBlockedBySni, "", nil, nil),
			StatusDto{Code: "DETECTED", Msg: "TLS blocked by SNI", Reason: "CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI"}, webhost.ErrBlockedBySni},
		{webhostAliveStatus(inetutil.ErrTcpConnTimeout, "", nil, nil),
			StatusDto{Code: "DETECTED", Msg: "tcp: connection timeout", Reason: "INETUTIL_ERR_TCP_CONN_TIMEOUT"}, inetutil.ErrTcpConnTimeout},
		{webhostAliveStatus(inetutil.ErrTlsInvalidKeyShare, "", nil, nil),
			StatusDto{Code: "ERR", Msg: "tls: invalid key share", Reason: "INETUTIL_ERR_TLS_INVALID_KEY_SHARE"}, inetutil.ErrTlsInvalidKeyShare},
		{cidrWhitelistDto(cidrwhitelist.ErrNoInetAccess).Status, StatusDto{
			Code: "NO_INTERNET_ACCESS", Msg: "It seems that there is no Internet access (even to resources from the whitelist)",
			Reason: "CHECKERS_CIDRWHITELIST_ERR_NO_INET_ACCESS",
		}, cidrwhitelist.ErrNoInetAccess},
		{whoamiDto(whoami.Result{}, context.Canceled).Status,
			StatusDto{Code: "CANCELED", Msg: "Canceled", Reason: "CANCELED"}, context.Canceled},
		{cidrWhitelistDto(context.Canceled).Status,
			StatusDto{Code: "CANCELED", Msg: "Canceled", Reason: "CANCELED"}, context.Canceled},
		{dnsStatus(context.Canceled),
			StatusDto{Code: "CANCELED", Msg: "Canceled", Reason: "CANCELED"}, context.Canceled},
		{webhostAliveStatus(context.Canceled, "", nil, nil),
			StatusDto{Code: "CANCELED", Msg: "Canceled", Reason: "CANCELED"}, context.Canceled},
		{webhostDetectionStatus(webhost.Failed, context.Canceled),
			StatusDto{Code: "CANCELED", Msg: "Canceled", Reason: "CANCELED"}, context.Canceled},
		{webhostAliveStatus(webhost.ErrDnsNotFound, "", nil, nil),
			StatusDto{Code: "DETECTED", Msg: "dns: NXDOMAIN", Reason: "CHECKERS_WEBHOST_ERR_DNS_NOT_FOUND"}, webhost.ErrDnsNotFound},
		{webhostAliveStatus(webhost.ErrDnsLocalAddr, "", nil, nil),
			StatusDto{Code: "DETECTED", Msg: "dns: local IP", Reason: "CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR"}, webhost.ErrDnsLocalAddr},
		{webhostAliveStatus(webhost.ErrDnsNoAddr, "", nil, nil),
			StatusDto{Code: "DETECTED", Msg: "dns: no IPv4 address", Reason: "CHECKERS_WEBHOST_ERR_DNS_NO_ADDR"}, webhost.ErrDnsNoAddr},
		{webhostAliveStatus(&net.DNSError{Err: "i/o timeout", Name: "blocked.example"}, "", nil, nil),
			StatusDto{Code: "DNS_PROBLEM", Msg: "i/o timeout", Reason: "UNKNOWN"}, ErrUnknownReason},
	} {
		if !statusEqual(tt.status, tt.want) || ErrorFromReason(tt.status.Reason) != tt.err {
			t.Errorf("got status %+v, want %+v and reason %v", tt.status, tt.want, tt.err)
		}
	}

	resolved := WebhostItem(webhost.Item{
		Group: "Facebook",
		Result: webhost.SingleResult{
			Alive:          webhost.ErrDnsNotFound,
			Tcp1620:        webhost.ErrSkip,
			Siberian:       webhost.ErrSkip,
			ResolveDetails: []webhost.ResolveDetail{{Host: "www.facebook.com", Detail: "no such host (NXDOMAIN)"}},
		},
	})
	wantAlive := StatusDto{
		Code:    "DETECTED",
		Msg:     "dns: NXDOMAIN",
		Reason:  "CHECKERS_WEBHOST_ERR_DNS_NOT_FOUND",
		Details: []StatusDetailDto{{Endpoint: "www.facebook.com", Detail: "no such host (NXDOMAIN)"}},
	}
	if !reflect.DeepEqual(resolved.Alive, wantAlive) {
		t.Fatalf("WebhostItem().Alive = %+v, want %+v", resolved.Alive, wantAlive)
	}

	localItem := WebhostItem(webhost.Item{
		Group: "Instagram",
		Result: webhost.SingleResult{
			IpInfo:         inetlookup.IpInfo{Ip: netip.MustParseAddr("127.0.0.2"), IpKind: inetutil.IpLoopback},
			Alive:          webhost.ErrDnsLocalAddr,
			Tcp1620:        webhost.ErrSkip,
			Siberian:       webhost.ErrSkip,
			ResolveDetails: []webhost.ResolveDetail{{Host: "www.instagram.com", Detail: "127.0.0.2 (loopback)"}},
		},
	})
	wantLocalAlive := StatusDto{
		Code:    "DETECTED",
		Msg:     "dns: local IP",
		Reason:  "CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR",
		Details: []StatusDetailDto{{Endpoint: "www.instagram.com", Detail: "127.0.0.2 (loopback)"}},
	}
	if localItem.IP != "127.0.0.2" || localItem.IpKind != inetutil.IpLoopback || !reflect.DeepEqual(localItem.Alive, wantLocalAlive) {
		t.Fatalf("WebhostItem(ErrDnsLocalAddr) = %+v, want IP=127.0.0.2 loopback Alive=%+v", localItem, wantLocalAlive)
	}
}

func TestDnsNon2xxReason(t *testing.T) {
	single := dnsStatuses([]error{dns.ErrDohNon2xxResp})
	want := []StatusDto{{Code: "OK", Msg: "Ok", Reason: "CHECKERS_DNS_ERR_DOH_NON_2XX_RESP"}}
	if !reflect.DeepEqual(single, want) || ErrorFromReason(single[0].Reason) != dns.ErrDohNon2xxResp {
		t.Fatalf("got %+v, want %+v and the original DoH reason", single, want)
	}
	combined := dnsStatuses([]error{dns.ErrDohNon2xxResp, dns.ErrProviderTimeout})
	want = []StatusDto{
		{Code: "NON_2XX_RESP", Msg: "Non-2xx response", Reason: "CHECKERS_DNS_ERR_DOH_NON_2XX_RESP"},
		{Code: "PROVIDER_TIMEOUT", Msg: "Provider timeout", Reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT"},
	}
	if !reflect.DeepEqual(combined, want) {
		t.Fatalf("got %+v, want %+v", combined, want)
	}
}

func TestDnsStatusesCollapseIdenticalResults(t *testing.T) {
	errs := []error{
		dns.ErrNxdomainSpoofing,
		dns.ErrProviderTimeout,
		&net.DNSError{Err: "i/o timeout", Name: "first.example", IsTimeout: true},
		inetutil.ErrTcpReadTimeout,
		dns.ErrNxdomainSpoofing,
		dns.ErrProviderTimeout,
		&net.DNSError{Err: "i/o timeout", Name: "second.example", IsTimeout: true},
		inetutil.ErrTcpWriteTimeout,
		inetutil.ErrTcpReadTimeout,
		errors.New("first internal failure"),
		errors.New("second internal failure"),
	}
	want := []StatusDto{
		dnsStatus(dns.ErrNxdomainSpoofing),
		dnsStatus(dns.ErrProviderTimeout),
		{Code: "DNS_PROBLEM", Msg: "i/o timeout", Reason: "UNKNOWN"},
		dnsStatus(inetutil.ErrTcpReadTimeout),
		dnsStatus(inetutil.ErrTcpWriteTimeout),
		{Code: "INTERNAL_ERR", Msg: "Internal error", Reason: "UNKNOWN"},
	}
	if got := dnsStatuses(errs); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestDnsProviderStatusesIncludesEndpointDetails(t *testing.T) {
	got := dnsProviderStatuses(dns.ProviderResult{
		Errs: dns.NormalizeErrors(
			dns.ErrProviderHijacking,
			dns.ErrNxdomainSpoofing,
			&net.DNSError{Err: "i/o timeout", Name: "www.youtube.com"},
			&net.DNSError{Err: "server misbehaving", Name: "www.youtube.com"},
			dns.ErrProviderTimeout,
		),
		Findings: []dns.Finding{
			{Err: dns.ErrProviderHijacking, Endpoint: "8.8.8.8:53", Detail: "198.51.100.1 (AS12389; Example ISP)"},
			{Err: dns.ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.youtube.com"},
			{Err: dns.ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.facebook.com"},
			{Err: &net.DNSError{Err: "i/o timeout"}, Endpoint: "8.8.4.4:53", Detail: "i/o timeout"},
			{Err: &net.DNSError{Err: "server misbehaving"}, Endpoint: "8.8.4.5:53", Detail: "server misbehaving"},
			{Err: dns.ErrProviderTimeout},
		},
	})
	want := []StatusDto{
		{
			Code: "PROVIDER_HIJACKING", Reason: "CHECKERS_DNS_ERR_PROVIDER_HIJACKING", Msg: "Provider hijacking",
			Details: []StatusDetailDto{{Endpoint: "8.8.8.8:53", Detail: "198.51.100.1 (AS12389; Example ISP)"}},
		},
		{
			Code: "NXDOMAIN_SPOOFING", Reason: "CHECKERS_DNS_ERR_NXDOMAIN_SPOOFING", Msg: "NXDOMAIN spoofing",
			Details: []StatusDetailDto{{Endpoint: "8.8.8.8:53", Detail: "www.youtube.com, www.facebook.com"}},
		},
		{
			Code: "PROVIDER_TIMEOUT", Reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT", Msg: "Provider timeout",
		},
		{
			Code: "DNS_PROBLEM", Reason: "UNKNOWN", Msg: "DNS problem",
			Details: []StatusDetailDto{
				{Endpoint: "8.8.4.4:53", Detail: "i/o timeout"},
				{Endpoint: "8.8.4.5:53", Detail: "server misbehaving"},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	raw, err := (&ReportDto{
		Version: version,
		Dns:     &DnsDto{Plain: &DnsReportDto{Providers: map[string][]StatusDto{"Google DNS": got}}},
	}).Encode("json")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "details.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := Import(file)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(imported.Dns.Plain.Providers["Google DNS"], want) {
		t.Fatalf("imported details = %+v, want %+v", imported.Dns.Plain.Providers["Google DNS"], want)
	}

	verdict := DnsLeakVerdict(dns.AssessLeak(
		[]inetlookup.IpInfoStrings{{Ip: "198.51.100.1", Asn: "AS12345", Location: "RU"}},
		&inetlookup.IpInfoStrings{Asn: "AS24940", Org: "Hetzner", Location: "DE"},
	))
	if verdict == nil || verdict.Code != "DETECTED" || verdict.Reason != "CHECKERS_DNS_ERR_LEAK_POSSIBLE" ||
		len(verdict.Details) != 1 || verdict.Details[0].Detail != "DE (AS24940; Hetzner)" {
		t.Fatalf("unexpected DnsLeakVerdict = %+v", verdict)
	}
	leakRaw, err := (&ReportDto{
		Version: version,
		Dns:     &DnsDto{Leak: &DnsLeakDto{Status: StatusDto{Code: "OK", Msg: "Ok", Reason: "NONE"}, Verdict: verdict}},
	}).Encode("yaml")
	if err != nil {
		t.Fatal(err)
	}
	leakFile := filepath.Join(t.TempDir(), "leak-verdict.yaml")
	if err := os.WriteFile(leakFile, leakRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	importedLeak, err := Import(leakFile)
	if err != nil {
		t.Fatal(err)
	}
	if importedLeak.Dns == nil || importedLeak.Dns.Leak == nil || !reflect.DeepEqual(importedLeak.Dns.Leak.Verdict, verdict) {
		t.Fatalf("imported leak verdict = %+v, want %+v", importedLeak.Dns, verdict)
	}
}

func TestImportPartial(t *testing.T) {
	partialWebhost, err := os.ReadFile(filepath.Join("testdata", "partial-webhost-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		raw  string
		want ReportDto
	}{
		{"dns-only", `{"Version":1,"Dns":{"Doh":{"Providers":{}}}}`, ReportDto{
			Dns: &DnsDto{Doh: &DnsReportDto{Providers: map[string][]StatusDto{}}},
		}},
		{"empty-timeout", "version: 1\nwebhost:\n  saved:\n    farmtimeout: true\n    items: []\n", ReportDto{
			Webhost: map[string]WebhostDto{"saved": {Items: []WebhostItemDto{}, FarmTimeout: true}},
		}},
		{"webhost-with-null-section", string(partialWebhost), ReportDto{
			Webhost: map[string]WebhostDto{"timed out": {FarmTimeout: true}},
		}},
		{"empty-webhost", `{"Version":1,"Webhost":{"saved":{"Items":[]}}}`, ReportDto{
			Webhost: map[string]WebhostDto{"saved": {Items: []WebhostItemDto{}}},
		}},
		{"missing-reason", `{"Version":1,"CidrWhitelist":{"Status":{"Code":"NOT_DETECTED"}}}`, ReportDto{
			CidrWhitelist: &CidrWhitelistDto{Status: StatusDto{Code: "NOT_DETECTED"}},
		}},
		{"yaml-trailing-newlines", "version: 1\nwhoami:\n  status:\n    code: ERR\n    reason: UNKNOWN\n    msg: |+\n      saved error\n\n", ReportDto{
			Whoami: &WhoamiDto{Status: StatusDto{Code: "ERR", Msg: "saved error\n\n", Reason: "UNKNOWN"}},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "report")
			if err := os.WriteFile(file, []byte(tt.raw), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := Import(file)
			if err != nil {
				t.Fatal(err)
			}
			tt.want.Version = 1
			if !reflect.DeepEqual(*got, tt.want) {
				t.Fatalf("got %#v, want %#v", *got, tt.want)
			}
		})
	}
}

func TestImportVersion(t *testing.T) {
	for _, tt := range []struct {
		raw, want string
	}{
		{`{"Whoami":{"Status":{"Code":"OK"}}}`, "unversioned"},
		{"whoami: {}\n", "unversioned"},
		{`{"Version":2,"Whoami":{}}`, "unsupported ALL report version 2"},
		{"version: 2\nwhoami: {}\n", "unsupported ALL report version 2"},
		{"version: 1.5\nwhoami: {}\n", "version must be an integer"},
		{"version: 1.0\nwhoami: {}\n", "version must be an integer"},
		{`{"Version":1.0,"Whoami":{}}`, "cannot unmarshal number 1.0"},
	} {
		file := filepath.Join(t.TempDir(), "report")
		if err := os.WriteFile(file, []byte(tt.raw), 0600); err != nil {
			t.Fatal(err)
		}
		if report, err := Import(file); report != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("import %q: got %v, want %q", tt.raw, err, tt.want)
		}
	}
}

func TestImportRejectsInvalid(t *testing.T) {
	for _, raw := range []string{
		"", " \n", "null", "[]", "42", "text", "{}", "unknown: value",
		`{"Version":1,"Unknown":true}`, `{"Version":1,"Dns":{}}`, `{"Version":1,"Dns":{"Plain":null,"Doh":null,"Leak":null}}`, `{"Version":1,"Webhost":{}}`,
		"version: 1\nwebhost: {missing: null}",
		`{"Whoami":`, "whoami:\n  status: [", `{"Whoami":[]}`, `{"Dns":{"Plain":true}}`,
		`{"Webhost":{"saved":[]}}`, `{"Whoami":{}} {"Whoami":{}}`,
		"version: 1\nwhoami: {}\n---\nwhoami: {}\n", "version: 1\nwhoami: {}\n---\n",
	} {
		t.Run(raw, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "report")
			if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if got, err := Import(file); err == nil || got != nil {
				t.Fatalf("accepted invalid report: %#v, error: %v", got, err)
			}
		})
	}
	if _, err := Import(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v, want missing file error", err)
	}
}

func TestImportRejectsUnsafeInput(t *testing.T) {
	dir := t.TempDir()
	aliased := filepath.Join(dir, "aliased.yaml")
	raw := "version: 1\nwhoami:\n  status: {code: OK, msg: Ok, reason: NONE}\nfuture: &x [1]\nmore: *x\n"
	if err := os.WriteFile(aliased, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(aliased); err == nil || !strings.Contains(err.Error(), "aliases") {
		t.Fatalf("got %v, want YAML alias error", err)
	}
	oversized := filepath.Join(dir, "oversized.json")
	if err := os.WriteFile(oversized, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(oversized, maxReportBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(oversized); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("got %v, want size error", err)
	}
}

func TestWebhostOutputCompatibility(t *testing.T) {
	item := WebhostItem(webhost.Item{
		Group: "example",
		Result: webhost.SingleResult{
			IpInfo: inetlookup.IpInfo{Org: "Example", Asn: 64500, CountryIso: "ZZ", Ip: netip.MustParseAddr("192.0.2.1"), Subnet: netip.MustParsePrefix("192.0.2.0/24")},
			Tls:    &webhost.Tls{V: "1.3", San: []string{"example.test"}, Cn: "example.test"},
		},
	})
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			marshal, unmarshal, key := json.Marshal, json.Unmarshal, "FarmTimeout"
			if format == "yaml" {
				marshal, unmarshal, key = yaml.Marshal, yaml.Unmarshal, "farmtimeout"
			}
			fixture, err := os.ReadFile("testdata/webhost-section." + format)
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			if err := unmarshal(fixture, &want); err != nil {
				t.Fatal(err)
			}
			for _, timeout := range []bool{false, true} {
				body, err := marshal(WebhostDto{Items: []WebhostItemDto{item}, FarmTimeout: timeout})
				if err != nil {
					t.Fatal(err)
				}
				var got map[string]any
				if err := unmarshal(body, &got); err != nil {
					t.Fatal(err)
				}
				if got[key] != timeout {
					t.Fatalf("got timeout %v, want %v", got[key], timeout)
				}
				delete(got, key)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("existing report fields changed: %s", body)
				}
			}
		})
	}
}

func TestWriteFileKeepsExistingReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := NewReport()
	report.Whoami = &WhoamiDto{Ip: "192.0.2.42"}
	saved, err := report.WriteFile(path, "json")
	if err != nil || saved != filepath.Join(filepath.Dir(path), "report-2.json") {
		t.Fatalf("second report = %q, %v", saved, err)
	}
	if previous, err := os.ReadFile(path); err != nil || string(previous) != "previous" {
		t.Fatalf("previous report = %q, %v", previous, err)
	}
	if imported, err := Import(saved); err != nil || imported.Whoami.Ip != report.Whoami.Ip {
		t.Fatalf("new report = %+v, %v", imported, err)
	}
}

func TestWriteFilePreservesConcurrentReports(t *testing.T) {
	type result struct {
		path string
		ip   string
		err  error
	}
	path := filepath.Join(t.TempDir(), "report.json")
	start := make(chan struct{})
	saved := make(chan result, 2)
	for _, ip := range []string{"192.0.2.1", "192.0.2.2"} {
		go func() {
			report := NewReport()
			report.Whoami = &WhoamiDto{Ip: ip}
			<-start
			name, err := report.WriteFile(path, "json")
			saved <- result{name, ip, err}
		}()
	}
	close(start)
	names := make(map[string]bool)
	for range 2 {
		got := <-saved
		if got.err != nil {
			t.Fatal(got.err)
		}
		if names[got.path] {
			t.Fatalf("both reports used %q", got.path)
		}
		names[got.path] = true
		report, err := Import(got.path)
		if err != nil || report.Whoami == nil || report.Whoami.Ip != got.ip {
			t.Fatalf("report %q = %+v, %v, want %s", got.path, report, err, got.ip)
		}
	}
}

func TestWebhostExtendedFieldsRoundTripAndLegacyCompat(t *testing.T) {
	report := NewReport()
	notBefore := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	notAfter := time.Date(2027, 5, 1, 12, 0, 0, 0, time.UTC)
	const sha256Hex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	report.Webhost["Popular"] = WebhostDto{
		Items: []WebhostItemDto{
			WebhostItem(webhost.Item{
				Group: "Example",
				Result: webhost.SingleResult{
					IpInfo: inetlookup.IpInfo{Ip: netip.MustParseAddr("198.51.100.1")},
					Port:   443,
					Sni:    "example.com",
					Tls: &webhost.Tls{
						V:                 "1.3",
						Alpn:              "h2",
						Cipher:            "TLS_AES_128_GCM_SHA256",
						Issuer:            "Example CA (Example Inc)",
						NotBefore:         notBefore.Format(time.RFC3339),
						NotAfter:          notAfter.Format(time.RFC3339),
						Fingerprint:       sha256Hex,
						Chain:             []string{"example.com", "Example CA (Example Inc)"},
						SelfSigned:        true,
						Untrusted:         true,
						HostnameMismatch:  true,
						HostnameUnchecked: true,
						Cn:                "example.com",
						San:               []string{"example.com"},
					},
					Http: &webhost.HttpInfo{
						Proto:    "HTTP/2.0",
						Status:   302,
						Server:   "nginx",
						Location: "https://notice.invalid/",
						AltSvc:   "h3",
					},
					TcpTime:  11 * time.Millisecond,
					TlsTime:  18 * time.Millisecond,
					HttpTime: 24 * time.Millisecond,
				},
			}),
			WebhostItem(webhost.Item{
				Group: "Blocked",
				Result: webhost.SingleResult{
					IpInfo:        inetlookup.IpInfo{Ip: netip.MustParseAddr("198.51.100.2")},
					Port:          443,
					Sni:           "blocked.example",
					TcpTime:       9 * time.Millisecond,
					Alive:         webhost.ErrBlockedBySni,
					SniBlockCause: inetutil.ErrTcpConnReset,
					Tcp1620:       webhost.ErrSkip,
					Siberian:      inetutil.ErrTlsHandshakeTimeout,
				},
			}),
		},
	}

	path := filepath.Join(t.TempDir(), "extended.json")
	if _, err := report.WriteFile(path, "json"); err != nil {
		t.Fatal(err)
	}
	imported, err := Import(path)
	if err != nil {
		t.Fatal(err)
	}
	items := imported.Webhost["Popular"].Items
	if len(items) != 2 {
		t.Fatalf("imported items = %d, want 2", len(items))
	}
	first := items[0]
	if first.Port != 443 || first.Sni != "example.com" ||
		first.TcpMs == nil || *first.TcpMs != 11 ||
		first.TlsMs == nil || *first.TlsMs != 18 ||
		first.HttpMs == nil || *first.HttpMs != 24 ||
		first.Tls == nil || first.Tls.Alpn != "h2" || first.Tls.Cipher != "TLS_AES_128_GCM_SHA256" ||
		first.Tls.Issuer != "Example CA (Example Inc)" ||
		first.Tls.NotBefore != "2026-05-01T12:00:00Z" ||
		first.Tls.NotAfter != "2027-05-01T12:00:00Z" ||
		first.Tls.Fingerprint != sha256Hex ||
		!reflect.DeepEqual(first.Tls.Chain, []string{"example.com", "Example CA (Example Inc)"}) ||
		!first.Tls.SelfSigned || !first.Tls.Untrusted || !first.Tls.HostnameMismatch || !first.Tls.HostnameUnchecked ||
		first.Http == nil || first.Http.Proto != "HTTP/2.0" || first.Http.Status != 302 ||
		first.Http.Server != "nginx" || first.Http.Location != "https://notice.invalid/" || first.Http.AltSvc != "h3" {
		t.Fatalf("extended webhost fields lost on round-trip: %+v", first)
	}
	blocked := items[1]
	wantDetails := []StatusDetailDto{{Endpoint: "blocked.example", Detail: "tcp: connection reset"}}
	if blocked.TcpMs == nil || *blocked.TcpMs != 9 || blocked.TlsMs != nil ||
		blocked.Alive.Reason != "CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI" || !reflect.DeepEqual(blocked.Alive.Details, wantDetails) {
		t.Fatalf("blocked item = %+v, want TcpMs=9, SNI details %+v", blocked, wantDetails)
	}

	// Legacy v1 report without the new optional fields still imports cleanly.
	legacyPath := filepath.Join(t.TempDir(), "legacy.yaml")
	if err := os.WriteFile(legacyPath, []byte("version: 1\nwebhost:\n  Old:\n    items:\n      - group: LegacyHost\n        ip: 192.0.2.9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Import(legacyPath)
	if err != nil || len(legacy.Webhost["Old"].Items) != 1 || legacy.Webhost["Old"].Items[0].Port != 0 {
		t.Fatalf("legacy report compat broken: %+v, %v", legacy, err)
	}
}

func TestFinalizeCanceledPartialReport(t *testing.T) {
	cfg := config.Clone()
	cfg.All.Checkers = []string{"whoami", "cidrwhitelist", "dns", "webhost"}
	cfg.Checkers.Webhost.Sections = []config.WebhostSection{{Name: "Completed"}, {Name: "Partial"}}
	cfg.Checkers.Dns.Leak.Times = 2
	cfg.Checkers.Dns.Resolve.Targets = []config.DnsTarget{{Host: "example.com"}}
	cfg.Checkers.Dns.Resolve.Providers = []config.DnsProvider{
		{
			Name:  "DoneDNS",
			Plain: config.DnsProviderHosts{Hosts: []string{"1.1.1.1:53"}},
			DoH:   config.DnsProviderHosts{Hosts: []string{"https://dns.google/dns-query"}},
		},
		{
			Name:  "PendingDNS",
			Plain: config.DnsProviderHosts{Hosts: []string{"8.8.8.8:53"}},
			DoH:   config.DnsProviderHosts{Hosts: []string{"https://cloudflare-dns.com/dns-query"}},
		},
	}
	t.Cleanup(config.Override(cfg))

	plan := ConfiguredPlan().Prepare()
	report := NewReport()
	report.Merge(&ReportDto{
		Whoami: &WhoamiDto{Ip: "192.0.2.1", Status: StatusDto{Code: "OK", Msg: "Ok", Reason: "NONE"}},
		Dns: &DnsDto{
			Leak:  &DnsLeakDto{Items: []inetlookup.IpInfoStrings{{Ip: "198.51.100.5"}}},
			Plain: &DnsReportDto{Providers: map[string][]StatusDto{"DoneDNS": {{Code: "OK", Msg: "Ok", Reason: "NONE"}}}},
		},
		Webhost: map[string]WebhostDto{
			"Completed": {Items: []WebhostItemDto{{Group: "DoneHost", IP: "198.51.100.1"}}},
			"Partial":   {Items: []WebhostItemDto{{Group: "PartialHost", IP: "198.51.100.2"}}},
		},
	})

	plan.FinalizeCanceled(report, func(task PlannedTask) bool {
		return task.Task == TaskWhoami || (task.Task == TaskWebhost && task.Section == "Completed")
	})

	if report.Whoami.Status.Code != "OK" {
		t.Fatalf("completed Whoami overwritten: %+v", report.Whoami)
	}
	if report.CidrWhitelist == nil || report.CidrWhitelist.Status.Code != "CANCELED" {
		t.Fatalf("unfinished CIDR missing CANCELED: %+v", report.CidrWhitelist)
	}
	if len(report.Dns.Leak.Items) != 1 || report.Dns.Leak.Status.Code != "CANCELED" {
		t.Fatalf("partial DNS leak wrong: %+v", report.Dns.Leak)
	}
	if report.Dns.Plain.Status.Code != "CANCELED" ||
		report.Dns.Plain.Providers["DoneDNS"][0].Code != "OK" ||
		report.Dns.Plain.Providers["PendingDNS"][0].Code != "CANCELED" {
		t.Fatalf("partial DNS plain wrong: %+v", report.Dns.Plain)
	}
	if report.Dns.Doh.Status.Code != "CANCELED" ||
		report.Dns.Doh.Providers["DoneDNS"][0].Code != "CANCELED" ||
		report.Dns.Doh.Providers["PendingDNS"][0].Code != "CANCELED" {
		t.Fatalf("unfinished DNS DoH wrong: %+v", report.Dns.Doh)
	}
	if report.Webhost["Completed"].Status != nil {
		t.Fatalf("completed Webhost got status: %+v", report.Webhost["Completed"])
	}
	partial := report.Webhost["Partial"]
	if len(partial.Items) != 1 || partial.Status == nil || partial.Status.Code != "CANCELED" {
		t.Fatalf("partial Webhost wrong: %+v", partial)
	}

	path := filepath.Join(t.TempDir(), "partial.json")
	if _, err := report.WriteFile(path, "json"); err != nil {
		t.Fatal(err)
	}
	if imported, err := Import(path); err != nil || imported.Webhost["Partial"].Status == nil || imported.Webhost["Partial"].Status.Code != "CANCELED" {
		t.Fatalf("partial report import failed: %+v, %v", imported, err)
	}
}

func TestErrorFromStatusPreservesDetailsAndIdentity(t *testing.T) {
	if got := ErrorFromStatus(StatusDto{Code: "OK", Reason: "NONE"}); got != nil {
		t.Fatalf("OK status returned %v", got)
	}
	if got := ErrorFromStatus(StatusDto{Code: "ERR", Reason: "UNKNOWN"}); got != ErrUnknownReason {
		t.Fatalf("empty unknown status returned %v", got)
	}
	if got := ErrorFromStatus(StatusDto{Code: "ERR", Reason: "UNKNOWN", Msg: "dial failed"}); got == ErrUnknownReason || got.Error() != "dial failed" {
		t.Fatalf("unknown with msg = %v", got)
	}
	dnsErr := ErrorFromStatus(StatusDto{Code: "DNS_PROBLEM", Reason: "UNKNOWN", Msg: "server misbehaving"})
	if parsed, ok := errors.AsType[*net.DNSError](dnsErr); !ok || parsed.Err != "server misbehaving" {
		t.Fatalf("DNS_PROBLEM status returned %#v", dnsErr)
	}
	internalErr := ErrorFromStatus(StatusDto{Code: "INTERNAL_ERR", Reason: "UNKNOWN"})
	if internalErr == ErrUnknownReason || internalErr.Error() != "Internal error" {
		t.Fatalf("INTERNAL_ERR status returned %v", internalErr)
	}
	localErr := ErrorFromStatus(StatusDto{
		Code:   "ERR",
		Reason: "INETUTIL_ERR_LOCAL_INTERFACE",
		Msg:    `invalid local network interface "eth9": no such interface`,
	})
	if !errors.Is(localErr, inetutil.ErrLocalInterface) || !strings.Contains(localErr.Error(), "eth9") {
		t.Fatalf("local interface error = %v", localErr)
	}
}
