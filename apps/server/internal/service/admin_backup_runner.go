package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/backup"
)

const (
	backupPollInterval = 15 * time.Second
	backupHeartbeat    = 30 * time.Second
	backupLease        = 2 * time.Minute
	backupRunTimeout   = 12 * time.Hour
)

func backupSchedule(zone, clock string) (*time.Location, int, error) {
	parsed, err := time.Parse("15:04", clock)
	if err != nil || parsed.Format("15:04") != clock {
		return nil, 0, invalidBackupSettings("备份时间必须使用 24 小时制 HH:MM")
	}
	if zone == "" || zone == "Local" || len(zone) > 128 {
		return nil, 0, invalidBackupSettings("请输入 IANA 时区，例如 Asia/Shanghai")
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, 0, invalidBackupSettings("请输入有效的 IANA 时区，例如 Asia/Shanghai")
	}
	return location, parsed.Hour()*60 + parsed.Minute(), nil
}

func nextBackupTime(now time.Time, location *time.Location, minute int) time.Time {
	year, month, day := now.In(location).Date()
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	for {
		// 按实际时间找当天的第一个可用分钟，处理夏令时中跳过或重复的本地时刻。
		y, m, d := date.Date()
		for t := date.Add(-15 * time.Hour); t.Before(date.Add(39 * time.Hour)); t = t.Add(time.Minute) {
			local := t.In(location)
			ly, lm, ld := local.Date()
			if ly != y || lm != m || ld != d || local.Hour()*60+local.Minute() < minute {
				continue
			}
			if t.After(now) {
				return t
			}
			break
		}
		date = date.AddDate(0, 0, 1)
	}
}

func (s *AdminBackupService) StartScheduler() {
	go func() {
		ticker := time.NewTicker(backupPollInterval)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithTimeout(s.lifecycle, backupPollInterval)
			_, err := s.claimBackup(ctx, "", "")
			cancel()
			if err != nil && s.lifecycle.Err() == nil {
				s.logger.Error("scheduled backup check failed", "error", err)
			}
			select {
			case <-s.lifecycle.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *AdminBackupService) RunBackup(ctx context.Context, actor, requestID string) (BackupSettings, error) {
	if err := s.requirePlatformAdmin(ctx, actor); err != nil {
		return BackupSettings{}, err
	}
	return s.claimBackup(ctx, actor, requestID)
}

// claimBackup uses the database version to let only one server own the run.
func (s *AdminBackupService) claimBackup(ctx context.Context, actor, requestID string) (BackupSettings, error) {
	manual := actor != ""
	for range 4 {
		state, current, err := s.load(ctx)
		if err != nil {
			return BackupSettings{}, err
		}
		now := s.now().UTC()
		if state.RunID != "" && state.LeaseUntil.After(now) {
			if manual {
				return BackupSettings{}, backupConflict("已有备份任务正在运行")
			}
			return state.BackupSettings, nil
		}

		due := state.Enabled && state.NextRunAt != nil && !state.NextRunAt.After(now)
		if !manual && !due {
			if state.RunID == "" {
				return state.BackupSettings, nil
			}
			markBackupFinished(&state, now, "备份任务已中断")
			saved, err := s.save(ctx, current, state, nil)
			if err != nil || saved {
				return state.BackupSettings, err
			}
			continue
		}

		destination, destinationErr := s.resolveBackupDestination(state)
		if manual && destinationErr != nil {
			return BackupSettings{}, destinationErr
		}
		if !manual {
			location, clock, err := backupSchedule(state.TimeZone, state.Time)
			if err != nil {
				return BackupSettings{}, err
			}
			next := nextBackupTime(now, location, clock)
			state.NextRunAt = &next
		}
		var runID [12]byte
		rand.Read(runID[:])
		state.RunID = hex.EncodeToString(runID[:])
		objectName := fmt.Sprintf("bugodoc-backup-%s-%s.zip", now.Format("20060102T150405Z"), state.RunID)
		state.LeaseUntil = now.Add(backupLease)
		state.Status = &BackupStatus{State: "running", StartedAt: now, ObjectName: objectName}
		if destinationErr == nil {
			state.Status.ObjectName = destination.ObjectKey(objectName)
		} else {
			markBackupFinished(&state, now, destinationErr.Error())
		}
		audit := backupAudit(actor, requestID, AdminAuditActionExport, "手动执行全量备份", destination.Channel)
		saved, err := s.save(ctx, current, state, audit)
		if err != nil {
			return BackupSettings{}, err
		}
		if saved {
			if destinationErr == nil {
				go s.executeBackup(state.RunID, destination, objectName)
			}
			return state.BackupSettings, nil
		}
	}
	return BackupSettings{}, backupConflict("备份状态已更新，请重试")
}

func (s *AdminBackupService) executeBackup(runID string, destination backup.Destination, objectName string) {
	ctx, cancel := context.WithTimeout(s.lifecycle, backupRunTimeout)
	defer cancel()
	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		s.maintainBackupLease(heartbeatCtx, runID, cancel)
	}()

	message, err := s.createAndUploadBackup(ctx, destination, objectName)
	if ctx.Err() != nil && err != nil {
		message = "备份任务已中断或超过执行时限"
	}
	stopHeartbeat()
	<-heartbeatDone
	if err != nil {
		s.logger.Error("full backup failed", "object", objectName, "channel", destination.Channel, "error", err)
	}

	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(s.lifecycle), 15*time.Second)
	defer finishCancel()
	if err := s.updateBackupRun(finishCtx, runID, func(state *backupState) {
		markBackupFinished(state, s.now().UTC(), message)
	}); err != nil {
		s.logger.Error("cannot persist backup result", "object", objectName, "error", err)
	}
}

func (s *AdminBackupService) createAndUploadBackup(
	ctx context.Context, destination backup.Destination, objectName string,
) (string, error) {
	dir, err := os.MkdirTemp("", "bugodoc-backup-*")
	if err != nil {
		return "无法创建备份临时目录，请检查磁盘空间和权限", err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			s.logger.Error("cannot remove backup temporary directory", "error", err)
		}
	}()
	archivePath := filepath.Join(dir, objectName)
	if err := s.createArchive(ctx, archivePath); err != nil {
		return "生成全量备份包失败，请查看服务日志", err
	}
	if err := s.upload(ctx, destination, archivePath, objectName); err != nil {
		return "上传备份包失败：" + err.Error(), err
	}
	return "", nil
}

func (s *AdminBackupService) maintainBackupLease(ctx context.Context, runID string, cancel context.CancelFunc) {
	ticker := time.NewTicker(backupHeartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewCtx, renewCancel := context.WithTimeout(ctx, 15*time.Second)
			err := s.updateBackupRun(renewCtx, runID, func(state *backupState) {
				state.LeaseUntil = s.now().UTC().Add(backupLease)
			})
			renewCancel()
			if err != nil && ctx.Err() == nil {
				s.logger.Error("cannot renew backup lease", "error", err)
				cancel()
				return
			}
		}
	}
}

func (s *AdminBackupService) updateBackupRun(ctx context.Context, runID string, update func(*backupState)) error {
	for range 4 {
		state, current, err := s.load(ctx)
		if err != nil {
			return err
		}
		if state.RunID != runID || !state.LeaseUntil.After(s.now()) {
			return fmt.Errorf("backup lease has expired or been reassigned")
		}
		update(&state)
		saved, err := s.save(ctx, current, state, nil)
		if err != nil || saved {
			return err
		}
	}
	return fmt.Errorf("concurrent write to backup status")
}

func markBackupFinished(state *backupState, now time.Time, message string) {
	state.Status.State = "succeeded"
	if message != "" {
		state.Status.State = "failed"
	}
	state.Status.FinishedAt = &now
	state.Status.Message = message
	state.RunID = ""
	state.LeaseUntil = time.Time{}
}
