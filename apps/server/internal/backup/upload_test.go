package backup

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"os"
)

type uploadTransportFunc func(*http.Request) (*http.Response, error)

func (f uploadTransportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func uploadTestResponse(request *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: request,
	}
}

func uploadTestArchive(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestObjectBackupUpload(t *testing.T) {
	for _, provider := range []struct {
		channel, region, bucket, host, signature, privateHeader string
	}{
		{ChannelOSS, "cn-hangzhou", "backups", "backups.oss-cn-hangzhou.aliyuncs.com", "OSS4-HMAC-SHA256", "x-oss-object-acl"},
		{ChannelCOS, "ap-guangzhou", "backups-1250000000", "backups-1250000000.cos.ap-guangzhou.myqcloud.com", "AWS4-HMAC-SHA256", "x-amz-acl"},
	} {
		for _, test := range []struct {
			name     string
			partSize int64
			want     []string
		}{
			{"single", 12, []string{"put"}},
			{"multipart", 3, []string{"init", "part1", "part2", "complete"}},
			{"abort", 3, []string{"init", "part1", "abort"}},
		} {
			t.Run(provider.channel+"/"+test.name, func(t *testing.T) {
				const objectName = "bugodoc-backup.zip"
				const content = "12345"
				destination := Destination{Channel: provider.channel, Region: provider.region, Bucket: provider.bucket, Prefix: "/每日备份/", AccessKeyID: "key-id", SecretAccessKey: "test-secret"}
				var requests []string
				transport := uploadTransportFunc(func(request *http.Request) (*http.Response, error) {
					if request.URL.Scheme != "https" || request.URL.Host != provider.host || request.URL.Path != "/每日备份/"+objectName {
						t.Fatalf("unexpected destination: %s", request.URL)
					}
					if !strings.HasPrefix(request.Header.Get("Authorization"), provider.signature+" ") || request.Header.Get("x-amz-trailer") != "" {
						t.Fatalf("unexpected signing headers: %v", request.Header)
					}
					var body []byte
					if request.Body != nil {
						defer request.Body.Close()
						var err error
						body, err = io.ReadAll(request.Body)
						if err != nil {
							t.Fatal(err)
						}
					}
					query := request.URL.Query()
					status, reply, operation := http.StatusOK, "", ""
					switch {
					case request.Method == http.MethodPut && !query.Has("uploadId"):
						operation = "put"
						if string(body) != content || request.Header.Get(provider.privateHeader) != "private" {
							t.Fatalf("bad single upload: %q, %v", body, request.Header)
						}
					case request.Method == http.MethodPost && query.Has("uploads"):
						operation = "init"
						reply = `<InitiateMultipartUploadResult><Key>test</Key><UploadId>ticket</UploadId></InitiateMultipartUploadResult>`
						if provider.channel == ChannelCOS && request.Header.Get(provider.privateHeader) != "private" {
							t.Fatalf("missing private ACL: %v", request.Header)
						}
					case request.Method == http.MethodPut && query.Get("uploadId") == "ticket":
						part := query.Get("partNumber")
						operation = "part" + part
						if bodyByPart := map[string]string{"1": "123", "2": "45"}; string(body) != bodyByPart[part] {
							t.Fatalf("bad part %s body %q", part, body)
						}
						if test.name == "abort" {
							status, reply = http.StatusForbidden, `<Error><Code>AccessDenied</Code><Message>test-secret</Message></Error>`
						}
					case request.Method == http.MethodPost && query.Get("uploadId") == "ticket":
						operation = "complete"
						reply = `<CompleteMultipartUploadResult><ETag>done</ETag></CompleteMultipartUploadResult>`
						if !strings.Contains(string(body), "<PartNumber>2</PartNumber>") || (provider.channel == ChannelOSS && request.Header.Get(provider.privateHeader) != "private") {
							t.Fatalf("bad complete upload: %q, %v", body, request.Header)
						}
					case request.Method == http.MethodDelete && query.Get("uploadId") == "ticket":
						operation, status = "abort", http.StatusNoContent
					default:
						t.Fatalf("unexpected upload request: %s %s", request.Method, request.URL)
					}
					requests = append(requests, operation)
					response := uploadTestResponse(request, status, reply)
					response.Header.Set("ETag", `"part"`)
					return response, nil
				})
				err := uploadWithTransport(t.Context(), destination, uploadTestArchive(t, content), objectName, transport, test.partSize)
				if test.name == "abort" {
					if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "test-secret") {
						t.Fatalf("expected sanitized failure, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(test.want, requests) {
					t.Fatalf("want %v, got %v", test.want, requests)
				}
			})
		}
	}
}

func TestCTFileBackupUpload(t *testing.T) {
	for _, test := range []struct {
		name, url, result string
		status, calls     int
	}{
		{"success", "https://upload.ctfile.com/web/upload.do?key=ticket&maxsize=5", `{"code":"200"}`, 200, 2},
		{"over-size", "https://upload.ctfile.com/web/upload.do?key=ticket&maxsize=4", "", 0, 1},
		{"foreign-host", "https://upload.ctfile.com.foreign.example/web/upload.do?key=ticket", "", 0, 1},
		{"ticket-redirect", "", "", 307, 1},
		{"upload-redirect", "https://upload.ctfile.com/web/upload.do?key=ticket", "", 302, 2},
		{"provider-error", "https://upload.ctfile.com/web/upload.do?key=ticket", `{"code":403,"message":"test-secret"}`, 200, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			const content, objectName = "12345", "bugodoc-backup.zip"
			calls := 0
			transport := uploadTransportFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				defer request.Body.Close()
				if request.Method != http.MethodPost {
					t.Fatalf("unexpected request method %s", request.Method)
				}
				if calls == 1 {
					var data map[string]string
					if err := json.NewDecoder(request.Body).Decode(&data); err != nil {
						t.Fatal(err)
					}
					if request.URL.String() != ctFileUploadTicketURL || data["session"] != "test-secret" || data["folder_id"] != "0" {
						t.Fatalf("invalid ticket request: %s %v", request.URL, data)
					}
					if test.name == "ticket-redirect" {
						response := uploadTestResponse(request, test.status, "")
						response.Header.Set("Location", "https://foreign.example/")
						return response, nil
					}
					return uploadTestResponse(request, 200, fmt.Sprintf(`{"code":200,"upload_url":%q}`, test.url)), nil
				}
				if calls != 2 || request.URL.String() != test.url {
					t.Fatalf("unexpected upload request: %s", request.URL)
				}
				body, err := io.ReadAll(request.Body)
				if err != nil || int64(len(body)) != request.ContentLength {
					t.Fatalf("bad content length: %d %d (%v)", len(body), request.ContentLength, err)
				}
				request.Body = io.NopCloser(strings.NewReader(string(body)))
				if err := request.ParseMultipartForm(1024); err != nil {
					t.Fatal(err)
				}
				defer request.MultipartForm.RemoveAll()
				file, header, err := request.FormFile("file")
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				got, err := io.ReadAll(file)
				if err != nil || string(got) != content || header.Filename != objectName || request.FormValue("name") != objectName || request.FormValue("filesize") != "5" {
					t.Fatalf("bad upload form: %q, %v, %v", got, request.MultipartForm.Value, err)
				}
				response := uploadTestResponse(request, test.status, test.result)
				if test.name == "upload-redirect" {
					response.Header.Set("Location", "https://foreign.example/")
				}
				return response, nil
			})
			err := uploadWithTransport(t.Context(), Destination{Channel: ChannelCTFile, SessionToken: "test-secret"}, uploadTestArchive(t, content), objectName, transport, 64)
			if test.name == "success" && err != nil {
				t.Fatal(err)
			}
			if test.name != "success" && (err == nil || strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), "key=ticket")) {
				t.Fatalf("expected sanitized failure, got %v", err)
			}
			if calls != test.calls {
				t.Fatalf("expected %d requests, got %d", test.calls, calls)
			}
		})
	}
}
