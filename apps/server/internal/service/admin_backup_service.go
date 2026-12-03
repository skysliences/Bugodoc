package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/lifei6671/plaindoc/apps/server/internal/backup"
	"github.com/lifei6671/plaindoc/apps/server/internal/pkg/errcode"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
	"gorm.io/gorm"
)

type UpdateBackupSettingsInput struct {
	Enabled     bool               `json:"enabled"`
	Time        string             `json:"time"`
	TimeZone    string             `json:"timeZone"`
	Destination backup.Destination `json:"destination"`
}

type BackupDestinationView struct {
	Channel             string `json:"channel"`
	Region              string `json:"region,omitempty"`
	Bucket              string `json:"bucket,omitempty"`
	Prefix              string `json:"prefix,omitempty"`
	FolderID            string `json:"folderId,omitempty"`
	AccessKeyConfigured bool   `json:"accessKeyConfigured"`
	SecretConfigured    bool   `json:"secretConfigured"`
}

type BackupStatus struct {
	State      string     `json:"state"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	ObjectName string     `json:"objectName,omitempty"`
	Message    string     `json:"message,omitempty"`
}

type BackupSettings struct {
	Enabled     bool                  `json:"enabled"`
	Time        string                `json:"time"`
	TimeZone    string                `json:"timeZone"`
	Destination BackupDestinationView `json:"destination"`
	Status      *BackupStatus         `json:"status,omitempty"`
	NextRunAt   *time.Time            `json:"nextRunAt,omitempty"`
}

type backupState struct {
	BackupSettings
	SealedCredentials string    `json:"sealedCredentials,omitempty"`
	RunID             string    `json:"runId,omitempty"`
	LeaseUntil        time.Time `json:"leaseUntil,omitzero"`
}

type backupCredentials struct {
	AccessKeyID     string `json:"accessKeyId,omitempty"`
	SecretAccessKey string `json:"secretAccessKey,omitempty"`
	SessionToken    string `json:"sessionToken,omitempty"`
}

type AdminBackupService struct {
	repo          *repository.BackupRepository
	access        *AdminAccessService
	logger        *slog.Logger
	lifecycle     context.Context
	credentialKey []byte
	createArchive func(context.Context, string) error
	upload        func(context.Context, backup.Destination, string, string) error
	now           func() time.Time
}

func NewAdminBackupService(
	lifecycle context.Context, repo *repository.BackupRepository, access *AdminAccessService,
	logger *slog.Logger, jwtSecret string, createArchive func(context.Context, string) error,
) *AdminBackupService {
	derive := hmac.New(sha256.New, []byte(jwtSecret))
	derive.Write([]byte("bugodoc/backup/credentials/aead/v1"))
	if logger == nil {
		logger = slog.Default()
	}
	return &AdminBackupService{
		repo: repo, access: access, logger: logger, lifecycle: lifecycle, credentialKey: derive.Sum(nil),
		createArchive: createArchive, upload: backup.Upload, now: time.Now,
	}
}

func (s *AdminBackupService) GetSettings(ctx context.Context, actor string) (BackupSettings, error) {
	if err := s.requirePlatformAdmin(ctx, actor); err != nil {
		return BackupSettings{}, err
	}
	state, _, err := s.load(ctx)
	return state.BackupSettings, err
}

func (s *AdminBackupService) UpdateSettings(
	ctx context.Context, actor, requestID string, input UpdateBackupSettingsInput,
) (BackupSettings, error) {
	if err := s.requirePlatformAdmin(ctx, actor); err != nil {
		return BackupSettings{}, err
	}
	location, clock, err := backupSchedule(input.TimeZone, input.Time)
	if err != nil {
		return BackupSettings{}, err
	}
	destination := input.Destination
	destination.Channel = strings.TrimSpace(destination.Channel)
	destination.Region = strings.TrimSpace(destination.Region)
	destination.Bucket = strings.TrimSpace(destination.Bucket)
	destination.Prefix = strings.Trim(strings.TrimSpace(destination.Prefix), "/")
	destination.FolderID = strings.TrimSpace(destination.FolderID)
	destination.AccessKeyID = strings.TrimSpace(destination.AccessKeyID)
	destination.SecretAccessKey = strings.TrimSpace(destination.SecretAccessKey)
	destination.SessionToken = strings.TrimSpace(destination.SessionToken)
	switch destination.Channel {
	case "oss", "cos":
		destination.FolderID, destination.SessionToken = "", ""
	case "ctfile":
		destination.Region, destination.Bucket, destination.Prefix = "", "", ""
		destination.AccessKeyID, destination.SecretAccessKey = "", ""
	default:
		return BackupSettings{}, invalidBackupSettings("请选择有效的备份渠道")
	}
	if len(destination.AccessKeyID) > 4096 || len(destination.SecretAccessKey) > 4096 ||
		len(destination.SessionToken) > 4096 || len(destination.Prefix) > 850 ||
		len(destination.Region) > 128 || len(destination.Bucket) > 128 || len(destination.FolderID) > 64 {
		return BackupSettings{}, invalidBackupSettings("备份配置字段超出长度限制")
	}

	for range 4 {
		state, current, err := s.load(ctx)
		if err != nil {
			return BackupSettings{}, err
		}
		resolved := destination
		if state.Destination.Channel == destination.Channel {
			saved, err := s.openCredentials(state)
			if err != nil {
				// 轮换服务密钥后，管理员仍能通过重新输入凭据恢复备份。
				if input.Enabled && !hasBackupCredentials(resolved) {
					return BackupSettings{}, invalidBackupSettings("无法解密已保存的备份凭据，请重新输入")
				}
			} else {
				if resolved.AccessKeyID == "" {
					resolved.AccessKeyID = saved.AccessKeyID
				}
				if resolved.SecretAccessKey == "" {
					resolved.SecretAccessKey = saved.SecretAccessKey
				}
				if resolved.SessionToken == "" {
					resolved.SessionToken = saved.SessionToken
				}
			}
		}
		if input.Enabled {
			if err := backup.ValidateDestination(resolved); err != nil {
				return BackupSettings{}, invalidBackupSettings(err.Error())
			}
		}
		sealed, err := s.sealCredentials(resolved)
		if err != nil {
			return BackupSettings{}, err
		}
		if input.Enabled && (!state.Enabled || state.Time != input.Time || state.TimeZone != input.TimeZone || state.NextRunAt == nil) {
			next := nextBackupTime(s.now(), location, clock)
			state.NextRunAt = &next
		}
		if !input.Enabled {
			state.NextRunAt = nil
		}
		state.Enabled, state.Time, state.TimeZone = input.Enabled, input.Time, input.TimeZone
		state.Destination = BackupDestinationView{
			Channel: resolved.Channel, Region: resolved.Region, Bucket: resolved.Bucket, Prefix: resolved.Prefix,
			FolderID: resolved.FolderID, AccessKeyConfigured: resolved.AccessKeyID != "",
			SecretConfigured: resolved.SecretAccessKey != "" || resolved.SessionToken != "",
		}
		state.SealedCredentials = sealed
		audit := backupAudit(actor, requestID, AdminAuditActionUpdate, "更新全量备份设置", state.Destination.Channel)
		saved, err := s.save(ctx, current, state, audit)
		if err != nil {
			return BackupSettings{}, err
		}
		if saved {
			return state.BackupSettings, nil
		}
	}
	return BackupSettings{}, backupConflict("备份设置已更新，请重试")
}

func (s *AdminBackupService) requirePlatformAdmin(ctx context.Context, actor string) error {
	allowed, err := s.access.IsPlatformAdmin(ctx, actor)
	if err != nil {
		return err
	}
	if !allowed {
		return errcode.MapAdminSystemConfigError(errcode.ErrAdminForbidden)
	}
	return nil
}

func (s *AdminBackupService) load(ctx context.Context) (backupState, *models.SystemConfig, error) {
	record, err := s.repo.Load(ctx)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return backupState{BackupSettings: BackupSettings{
			Time: "03:00", TimeZone: "Asia/Shanghai", Destination: BackupDestinationView{Channel: "oss"},
		}}, nil, nil
	}
	if err != nil {
		return backupState{}, nil, err
	}
	var state backupState
	if err := json.Unmarshal([]byte(record.ConfigValueJSON), &state); err != nil {
		return backupState{}, nil, errors.New("无法读取全量备份配置")
	}
	return state, record, nil
}

func (s *AdminBackupService) save(
	ctx context.Context, record *models.SystemConfig, state backupState, audit *models.AuditLog,
) (bool, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return false, err
	}
	return s.repo.Save(ctx, record, string(encoded), audit)
}

func backupAudit(actor, requestID string, action AdminAuditAction, summary, channel string) *models.AuditLog {
	if actor == "" {
		return nil
	}
	detail, _ := json.Marshal(struct {
		Channel string `json:"channel"`
	}{Channel: channel})
	return &models.AuditLog{
		ActorUserID: &actor, RequestID: requestID, Module: string(AdminAuditModuleSystemConfig),
		Action: string(action), TargetType: "backup", TargetID: "backup", Summary: summary, DetailJSON: string(detail),
	}
}

func invalidBackupSettings(message string) error {
	return errcode.NewAppError(http.StatusBadRequest, response.CodeInvalidConfigValue, message)
}

func backupConflict(message string) error {
	return errcode.NewAppError(http.StatusConflict, response.CodeConfigVersionConflict, message)
}

func hasBackupCredentials(d backup.Destination) bool {
	if d.Channel == "ctfile" {
		return d.SessionToken != ""
	}
	return d.AccessKeyID != "" && d.SecretAccessKey != ""
}

func (s *AdminBackupService) credentialCipher() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.credentialKey)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *AdminBackupService) sealCredentials(d backup.Destination) (string, error) {
	credentials := backupCredentials{AccessKeyID: d.AccessKeyID, SecretAccessKey: d.SecretAccessKey, SessionToken: d.SessionToken}
	if credentials == (backupCredentials{}) {
		return "", nil
	}
	aead, err := s.credentialCipher()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(credentials)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(aead.Seal(nil, nil, raw, []byte(d.Channel))), nil
}

func (s *AdminBackupService) openCredentials(state backupState) (backupCredentials, error) {
	var credentials backupCredentials
	if state.SealedCredentials == "" {
		return credentials, nil
	}
	aead, err := s.credentialCipher()
	if err != nil {
		return credentials, err
	}
	sealed, err := base64.RawURLEncoding.DecodeString(state.SealedCredentials)
	if err != nil {
		return credentials, err
	}
	raw, err := aead.Open(nil, nil, sealed, []byte(state.Destination.Channel))
	if err != nil {
		return credentials, err
	}
	if err := json.Unmarshal(raw, &credentials); err != nil {
		return backupCredentials{}, err
	}
	return credentials, nil
}

func (s *AdminBackupService) resolveBackupDestination(state backupState) (backup.Destination, error) {
	credentials, err := s.openCredentials(state)
	if err != nil {
		return backup.Destination{}, invalidBackupSettings("无法解密已保存的备份凭据，请重新输入")
	}
	view := state.Destination
	d := backup.Destination{
		Channel: view.Channel, Region: view.Region, Bucket: view.Bucket, Prefix: view.Prefix, FolderID: view.FolderID,
		AccessKeyID: credentials.AccessKeyID, SecretAccessKey: credentials.SecretAccessKey, SessionToken: credentials.SessionToken,
	}
	if err := backup.ValidateDestination(d); err != nil {
		return backup.Destination{}, invalidBackupSettings(err.Error())
	}
	return d, nil
}
