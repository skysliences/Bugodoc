package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
	"gorm.io/gorm"
)

// NewBackupRemoteObjectReader 从备份数据库快照读取图床配置，生成逐对象的认证读取器。
func NewBackupRemoteObjectReader(ctx context.Context, snapshot *gorm.DB) (func(context.Context, string, string) (io.ReadCloser, error), error) {
	imageHosting := NewImageHostingService(repository.NewGormSystemConfigRepository(snapshot))
	config, err := imageHosting.GetConfig(ctx)
	if err != nil {
		return nil, errors.New("无法读取快照中的图床配置")
	}
	config.CloudflareR2.DownloadStrategy = ImageHostingDownloadStrategySigned
	config.CloudflareR2.SignedURLTTLSeconds = 60
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return func(ctx context.Context, providerName, objectKey string) (io.ReadCloser, error) {
		provider := ImageHostingProvider(providerName)
		var signedURL string
		var err error
		if provider == ImageHostingProviderAliyunOSS {
			signedURL, err = signBackupOSSObjectURL(config.AliyunOSS, objectKey)
		} else {
			signedURL, err = imageHosting.BuildObjectReadURL(ctx, config, BuildImageHostingObjectReadURLInput{
				Provider:  provider,
				ObjectKey: objectKey,
			})
		}
		if err != nil {
			return nil, errors.New("无法为图床备份生成读取授权")
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, signedURL, nil)
		if err != nil || !backupRemoteObjectURLAllowed(provider, request.URL) {
			return nil, errors.New("图床备份需要 OSS 或 R2 的官方 HTTPS 存储端点")
		}
		// 直接保存服务商返回的原始字节，用于和快照中的大小及校验值比对。
		request.Header.Set("Accept-Encoding", "identity")
		response, err := client.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("无法连接图床并读取备份对象")
		}
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			return nil, fmt.Errorf("图床读取对象失败，HTTP %d", response.StatusCode)
		}
		return response.Body, nil
	}, nil
}

func signBackupOSSObjectURL(config AliyunOSSImageHostingConfig, objectKey string) (string, error) {
	region := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(config.Region)), "oss-")
	endpoint, err := url.Parse(resolveAliyunOSSEndpoint(config.Endpoint, region))
	if err != nil || !backupRemoteObjectURLAllowed(ImageHostingProviderAliyunOSS, endpoint) {
		return "", errors.New("invalid OSS endpoint")
	}
	if region == "" {
		host := strings.TrimSuffix(strings.ToLower(endpoint.Hostname()), ".aliyuncs.com")
		region = strings.TrimPrefix(host[strings.LastIndex(host, ".")+1:], "oss-")
	}
	region = strings.TrimSuffix(region, "-internal")
	if config.AccessKeyID == "" || config.AccessKeySecret == "" || config.Bucket == "" ||
		region == "" || region == "oss" || strings.HasPrefix(region, "accelerate") {
		return "", errors.New("incomplete OSS configuration")
	}
	// V4 签名兼容已停止接受 V1 的新建存储桶。
	client, err := oss.New(endpoint.String(), config.AccessKeyID, config.AccessKeySecret, oss.AuthVersion(oss.AuthV4), oss.Region(region))
	if err != nil {
		return "", err
	}
	bucket, err := client.Bucket(config.Bucket)
	if err != nil {
		return "", err
	}
	return bucket.SignURL(objectKey, oss.HTTPGet, 60)
}

func backupRemoteObjectURLAllowed(provider ImageHostingProvider, endpoint *url.URL) bool {
	if endpoint.Scheme != "https" || endpoint.User != nil || (endpoint.Port() != "" && endpoint.Port() != "443") {
		return false
	}
	host := strings.ToLower(endpoint.Hostname())
	switch provider {
	case ImageHostingProviderCloudflareR2:
		return strings.HasSuffix(host, ".r2.cloudflarestorage.com")
	case ImageHostingProviderAliyunOSS:
		if !strings.HasSuffix(host, ".aliyuncs.com") {
			return false
		}
		storageHost := strings.TrimSuffix(host, ".aliyuncs.com")
		lastLabel := storageHost[strings.LastIndex(storageHost, ".")+1:]
		return lastLabel == "oss" || strings.HasPrefix(lastLabel, "oss-")
	default:
		return false
	}
}
