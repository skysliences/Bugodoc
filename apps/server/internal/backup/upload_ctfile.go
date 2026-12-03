package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const ctFileUploadTicketURL = "https://rest.ctfile.com/v1/public/file/upload"

type ctFileUploadResponse struct {
	Code      json.Number `json:"code"`
	UploadURL string      `json:"upload_url"`
}

func uploadCTFile(ctx context.Context, client *http.Client, destination Destination, file io.ReaderAt, name string, size int64) error {
	endpoint, err := requestCTFileUpload(ctx, client, destination)
	if err != nil {
		return err
	}
	if maximum, err := strconv.ParseInt(endpoint.Query().Get("maxsize"), 10, 64); err == nil && maximum > 0 && size > maximum {
		return errors.New("备份文件超过城通网盘允许的单文件大小")
	}

	const operation = "上传至城通网盘"
	payload, contentType, contentLength, err := ctFileMultipart(name, file, size)
	if err != nil {
		return uploadFailure(ctx, operation, 0)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), payload)
	if err != nil {
		return uploadFailure(ctx, operation, 0)
	}
	request.ContentLength = contentLength
	request.Header.Set("Content-Type", contentType)
	_, err = doCTFileRequest(client, request, operation)
	return err
}

func requestCTFileUpload(ctx context.Context, client *http.Client, destination Destination) (*url.URL, error) {
	const operation = "获取城通网盘上传地址"
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if destination.FolderID == "" {
		destination.FolderID = "0"
	}
	payload, err := json.Marshal(map[string]string{
		"session":   destination.SessionToken,
		"folder_id": destination.FolderID,
	})
	if err != nil {
		return nil, uploadFailure(ctx, operation, 0)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ctFileUploadTicketURL, bytes.NewReader(payload))
	if err != nil {
		return nil, uploadFailure(ctx, operation, 0)
	}
	request.Header.Set("Content-Type", "application/json")
	result, err := doCTFileRequest(client, request, operation)
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(result.UploadURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() != "upload.ctfile.com" ||
		(endpoint.Port() != "" && endpoint.Port() != "443") || endpoint.User != nil || endpoint.Fragment != "" ||
		endpoint.EscapedPath() != "/web/upload.do" {
		return nil, errors.New("城通网盘返回的上传地址无效")
	}
	return endpoint, nil
}

func doCTFileRequest(client *http.Client, request *http.Request, operation string) (ctFileUploadResponse, error) {
	ctx := request.Context()
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return ctFileUploadResponse{}, uploadFailure(ctx, operation, 0)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ctFileUploadResponse{}, uploadFailure(ctx, operation, response.StatusCode)
	}
	var result ctFileUploadResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&result); err != nil {
		return ctFileUploadResponse{}, uploadFailure(ctx, operation, 0)
	}
	status, _ := strconv.Atoi(result.Code.String())
	if status != http.StatusOK {
		return ctFileUploadResponse{}, uploadFailure(ctx, operation, status)
	}
	return result, nil
}

func ctFileMultipart(name string, file io.ReaderAt, size int64) (io.Reader, string, int64, error) {
	// 只缓存 multipart 头尾，文件从磁盘串流并携带准确的 Content-Length。
	var envelope bytes.Buffer
	writer := multipart.NewWriter(&envelope)
	if err := writer.WriteField("name", name); err != nil {
		return nil, "", 0, err
	}
	if err := writer.WriteField("filesize", strconv.FormatInt(size, 10)); err != nil {
		return nil, "", 0, err
	}
	if _, err := writer.CreateFormFile("file", name); err != nil {
		return nil, "", 0, err
	}
	boundary := envelope.Len()
	if err := writer.Close(); err != nil {
		return nil, "", 0, err
	}
	framing := envelope.Bytes()
	payload := io.MultiReader(bytes.NewReader(framing[:boundary]), io.NewSectionReader(file, 0, size), bytes.NewReader(framing[boundary:]))
	return payload, writer.FormDataContentType(), size + int64(len(framing)), nil
}
