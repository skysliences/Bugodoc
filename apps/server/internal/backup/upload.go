package backup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	ChannelOSS    = "oss"
	ChannelCOS    = "cos"
	ChannelCTFile = "ctfile"

	archiveContentType = "application/zip"
	uploadPartSize     = 64 << 20
	maxUploadParts     = 10_000
)

type Destination struct {
	Channel         string `json:"channel"`
	Region          string `json:"region,omitempty"`
	Bucket          string `json:"bucket,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
	AccessKeyID     string `json:"accessKeyId,omitempty"`
	SecretAccessKey string `json:"secretAccessKey,omitempty"`
	SessionToken    string `json:"sessionToken,omitempty"`
	FolderID        string `json:"folderId,omitempty"`
}

var (
	backupRegionPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)
	backupBucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	cosAppIDSuffix      = regexp.MustCompile(`-[0-9]+$`)
	ctFileFolderID      = regexp.MustCompile(`^d?[0-9]{1,20}$`)
	archiveNamePattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$`)
)

func ValidateDestination(destination Destination) error {
	switch destination.Channel {
	case ChannelOSS, ChannelCOS:
		if !backupRegionPattern.MatchString(destination.Region) {
			return errors.New("请填写有效的存储地域 ID")
		}
		if !backupBucketPattern.MatchString(destination.Bucket) {
			return errors.New("请填写有效的存储桶名称")
		}
		if destination.Channel == ChannelCOS && !cosAppIDSuffix.MatchString(destination.Bucket) {
			return errors.New("COS 存储桶名称必须包含 APPID 后缀")
		}
		prefix := strings.Trim(destination.Prefix, "/")
		if len(prefix) > 800 || !utf8.ValidString(prefix) || strings.ContainsRune(prefix, '\\') ||
			strings.ContainsFunc(prefix, unicode.IsControl) {
			return errors.New("对象路径前缀无效")
		}
		for segment := range strings.SplitSeq(prefix, "/") {
			if segment == "." || segment == ".." {
				return errors.New("对象路径前缀无效")
			}
		}
		if !validUploadCredential(destination.AccessKeyID) || !validUploadCredential(destination.SecretAccessKey) {
			return errors.New("请填写有效的存储服务访问密钥")
		}
	case ChannelCTFile:
		if !validUploadCredential(destination.SessionToken) {
			return errors.New("请填写城通网盘的开放接口 Session Token")
		}
		if destination.FolderID != "" && !ctFileFolderID.MatchString(destination.FolderID) {
			return errors.New("城通网盘文件夹 ID 应为数字，可带 d 前缀")
		}
	default:
		return errors.New("请选择有效的备份渠道")
	}
	return nil
}

func validUploadCredential(value string) bool {
	return value != "" && len(value) <= 4096 && !strings.ContainsFunc(value, func(r rune) bool {
		return r < '!' || r > '~'
	})
}

func (destination Destination) ObjectKey(objectName string) string {
	prefix := strings.Trim(destination.Prefix, "/")
	if destination.Channel == ChannelCTFile || prefix == "" {
		return objectName
	}
	return prefix + "/" + objectName
}

func Upload(ctx context.Context, destination Destination, archivePath string, objectName string) error {
	return uploadWithTransport(ctx, destination, archivePath, objectName, http.DefaultTransport, uploadPartSize)
}

func uploadWithTransport(ctx context.Context, destination Destination, archivePath string, objectName string, transport http.RoundTripper, partSize int64) error {
	if err := ValidateDestination(destination); err != nil {
		return err
	}
	if !archiveNamePattern.MatchString(objectName) {
		return errors.New("备份文件名无效")
	}
	file, err := os.Open(archivePath)
	if err != nil {
		return errors.New("无法打开本地备份文件")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("本地备份文件无效")
	}

	// 签名、上传票据和备份内容只发送给本次操作的目标地址。
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	key := destination.ObjectKey(objectName)
	size := info.Size()
	partSize = max(partSize, 1+(size-1)/maxUploadParts)
	switch destination.Channel {
	case ChannelOSS:
		return uploadOSS(ctx, client, destination, file, key, size, partSize)
	case ChannelCOS:
		return uploadCOS(ctx, client, destination, file, key, size, partSize)
	default:
		return uploadCTFile(ctx, client, destination, file, key, size)
	}
}

func uploadFailure(ctx context.Context, operation string, status int) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%s未完成: %w", operation, err)
	}
	if status >= 100 && status <= 599 {
		return fmt.Errorf("%s失败（状态码 %d）", operation, status)
	}
	return fmt.Errorf("%s失败", operation)
}
