package backup

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func uploadOSS(ctx context.Context, httpClient *http.Client, destination Destination, file io.ReaderAt, key string, size, partSize int64) error {
	endpoint := "https://oss-" + destination.Region + ".aliyuncs.com"
	client, err := oss.New(endpoint, destination.AccessKeyID, destination.SecretAccessKey,
		oss.HTTPClient(httpClient), oss.AuthVersion(oss.AuthV4), oss.Region(destination.Region))
	if err != nil {
		return uploadFailure(ctx, "初始化 OSS 客户端", 0)
	}
	bucket, err := client.Bucket(destination.Bucket)
	if err != nil {
		return uploadFailure(ctx, "初始化 OSS 存储桶", 0)
	}
	operationCtx := oss.WithContext(ctx)
	private := oss.ObjectACL(oss.ACLPrivate)
	contentType := oss.ContentType(archiveContentType)
	if size <= partSize {
		err = bucket.PutObject(key, io.NewSectionReader(file, 0, size), operationCtx, private, contentType, oss.ContentLength(size))
		return objectUploadResult(ctx, "上传至 OSS", err)
	}

	upload, err := bucket.InitiateMultipartUpload(key, operationCtx, contentType)
	if err != nil {
		return objectUploadResult(ctx, "初始化 OSS 分片上传", err)
	}
	if upload.UploadID == "" {
		return errors.New("OSS 未返回分片上传 ID")
	}
	upload.Key = key
	completed := false
	defer func() {
		if !completed {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			_ = bucket.AbortMultipartUpload(upload, oss.WithContext(cleanupCtx))
		}
	}()
	parts := make([]oss.UploadPart, 0, 1+(size-1)/partSize)
	for offset := int64(0); offset < size; offset += partSize {
		length := min(partSize, size-offset)
		part, err := bucket.UploadPart(upload, io.NewSectionReader(file, offset, length), length, len(parts)+1, operationCtx)
		if err != nil {
			return objectUploadResult(ctx, "上传 OSS 分片", err)
		}
		if part.ETag == "" {
			return errors.New("OSS 未确认分片上传结果")
		}
		parts = append(parts, part)
	}
	result, err := bucket.CompleteMultipartUpload(upload, parts, operationCtx, private)
	if err != nil {
		return objectUploadResult(ctx, "合并 OSS 分片", err)
	}
	if result.ETag == "" {
		return errors.New("OSS 未确认分片合并结果")
	}
	completed = true
	return nil
}

func uploadCOS(ctx context.Context, httpClient *http.Client, destination Destination, file io.ReaderAt, key string, size, partSize int64) error {
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String("https://cos." + destination.Region + ".myqcloud.com"),
		Region:       destination.Region,
		Credentials:  credentials.NewStaticCredentialsProvider(destination.AccessKeyID, destination.SecretAccessKey, ""),
		HTTPClient:   httpClient,
		// 腾讯云的 S3 兼容接口不接收 AWS 校验和 trailer。
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	bucket, object := aws.String(destination.Bucket), aws.String(key)
	contentType := aws.String(archiveContentType)
	if size <= partSize {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: bucket, Key: object, ACL: types.ObjectCannedACLPrivate,
			ContentType: contentType, ContentLength: aws.Int64(size), Body: io.NewSectionReader(file, 0, size),
		})
		return objectUploadResult(ctx, "上传至 COS", err)
	}

	upload, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: bucket, Key: object, ACL: types.ObjectCannedACLPrivate, ContentType: contentType,
	})
	if err != nil {
		return objectUploadResult(ctx, "初始化 COS 分片上传", err)
	}
	if aws.ToString(upload.UploadId) == "" {
		return errors.New("COS 未返回分片上传 ID")
	}
	completed := false
	defer func() {
		if !completed {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			_, _ = client.AbortMultipartUpload(cleanupCtx, &s3.AbortMultipartUploadInput{
				Bucket: bucket, Key: object, UploadId: upload.UploadId,
			})
		}
	}()
	parts := make([]types.CompletedPart, 0, 1+(size-1)/partSize)
	for offset := int64(0); offset < size; offset += partSize {
		length := min(partSize, size-offset)
		partNumber := aws.Int32(int32(len(parts) + 1))
		part, err := client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: bucket, Key: object, UploadId: upload.UploadId, PartNumber: partNumber,
			ContentLength: aws.Int64(length), Body: io.NewSectionReader(file, offset, length),
		})
		if err != nil {
			return objectUploadResult(ctx, "上传 COS 分片", err)
		}
		if aws.ToString(part.ETag) == "" {
			return errors.New("COS 未确认分片上传结果")
		}
		parts = append(parts, types.CompletedPart{ETag: part.ETag, PartNumber: partNumber})
	}
	result, err := client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: bucket, Key: object, UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		return objectUploadResult(ctx, "合并 COS 分片", err)
	}
	if aws.ToString(result.ETag) == "" {
		return errors.New("COS 未确认分片合并结果")
	}
	completed = true
	return nil
}

func objectUploadResult(ctx context.Context, operation string, err error) error {
	if err == nil {
		return nil
	}
	// SDK 错误正文可能包含密钥 ID、签名请求或存储地址，只保留状态码。
	var ossError oss.ServiceError
	if errors.As(err, &ossError) {
		return uploadFailure(ctx, operation, ossError.StatusCode)
	}
	var httpError interface{ HTTPStatusCode() int }
	if errors.As(err, &httpError) {
		return uploadFailure(ctx, operation, httpError.HTTPStatusCode())
	}
	return uploadFailure(ctx, operation, 0)
}
