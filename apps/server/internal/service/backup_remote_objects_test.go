package service

import (
	"net/url"
	"strings"
	"testing"
)

func TestBackupRemoteOSSSigning(t *testing.T) {
	for _, config := range []AliyunOSSImageHostingConfig{
		{Region: "oss-cn-hangzhou"},
		{Endpoint: "https://oss-cn-hangzhou-internal.aliyuncs.com"},
	} {
		config.Bucket = "example-bucket"
		config.AccessKeyID = "example-key"
		config.AccessKeySecret = "test-only"
		signed, err := signBackupOSSObjectURL(config, "a/图片.png")
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(signed)
		if err != nil || !backupRemoteObjectURLAllowed(ImageHostingProviderAliyunOSS, parsed) {
			t.Fatalf("invalid signed OSS URL: %v", err)
		}
		params := parsed.Query()
		if params.Get("x-oss-signature-version") != "OSS4-HMAC-SHA256" ||
			!strings.Contains(params.Get("x-oss-credential"), "/cn-hangzhou/oss/") || parsed.Path != "/a/图片.png" {
			t.Fatal("unexpected signed OSS request")
		}
	}
}

func TestBackupRemoteObjectHosts(t *testing.T) {
	for _, entry := range []struct {
		provider ImageHostingProvider
		endpoint string
		allowed  bool
	}{
		{ImageHostingProviderAliyunOSS, "https://bucket.oss-cn-hangzhou.aliyuncs.com/object", true},
		{ImageHostingProviderAliyunOSS, "http://bucket.oss-cn-hangzhou.aliyuncs.com/object", false},
		{ImageHostingProviderAliyunOSS, "https://bucket.oss-cn-hangzhou.aliyuncs.com.example.org/object", false},
		{ImageHostingProviderAliyunOSS, "https://third-party.oss-cn-hangzhou.example.org/object", false},
		{ImageHostingProviderAliyunOSS, "https://www.aliyuncs.com/object", false},
		{ImageHostingProviderCloudflareR2, "https://account.r2.cloudflarestorage.com/object", true},
		{ImageHostingProviderCloudflareR2, "https://account.r2.cloudflarestorage.com:8080/object", false},
		{ImageHostingProviderCloudflareR2, "https://account.r2.cloudflarestorage.com@example.org/object", false},
	} {
		endpoint, err := url.Parse(entry.endpoint)
		if err != nil {
			t.Fatal(err)
		}
		if got := backupRemoteObjectURLAllowed(entry.provider, endpoint); got != entry.allowed {
			t.Errorf("allowed(%q) = %v, want %v", entry.endpoint, got, entry.allowed)
		}
	}
}
