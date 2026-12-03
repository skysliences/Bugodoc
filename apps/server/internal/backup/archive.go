package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/config"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"gorm.io/gorm"
)

// ArchiveSource 包含实例数据快照及图床对象读取所需的依赖。
type ArchiveSource struct {
	DB                *gorm.DB
	Database          config.DatabaseConfig
	UploadRoot        string
	OpenRemoteObjects func(context.Context, *gorm.DB) (func(context.Context, string, string) (io.ReadCloser, error), error)
}

type archiveManifest struct {
	FormatVersion int       `json:"formatVersion"`
	CreatedAt     time.Time `json:"createdAt"`
	Driver        string    `json:"databaseDriver"`
	Database      string    `json:"databaseEntry"`
	Uploads       int       `json:"localFiles"`
	RemoteObjects int       `json:"remoteObjects"`
}

type archiveObjects struct {
	local      map[string]archiveObject
	remote     []archiveObject
	openRemote func(context.Context, string, string) (io.ReadCloser, error)
}

type archiveObject struct {
	StorageProvider string
	ObjectKey       string
	SizeBytes       int64
	ContentHashAlgo string
	ContentHash     string
}

// Create 写入数据库快照和本地、远端托管对象。失败时移除未完成的归档。
func (s ArchiveSource) Create(ctx context.Context, archivePath string) (resultErr error) {
	if s.DB == nil {
		return errors.New("备份数据库未配置")
	}
	driver, err := storage.NormalizeDriver(s.Database.Driver)
	if err != nil {
		return err
	}
	workDir, err := os.MkdirTemp(filepath.Dir(archivePath), "snapshot-")
	if err != nil {
		return fmt.Errorf("创建备份临时目录: %w", err)
	}
	defer os.RemoveAll(workDir)
	createdAt := time.Now().UTC()
	databaseEntry, objects, err := s.snapshot(ctx, driver, workDir)
	if err != nil {
		return fmt.Errorf("创建数据库快照: %w", err)
	}
	output, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("创建备份归档: %w", err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, output.Close())
		if resultErr != nil {
			_ = os.Remove(archivePath)
		}
	}()
	archive := zip.NewWriter(output)
	defer func() { resultErr = errors.Join(resultErr, archive.Close()) }()
	databaseFile, err := os.Open(filepath.Join(workDir, databaseEntry))
	if err != nil {
		return err
	}
	if err := addArchiveFile(ctx, archive, databaseEntry, databaseFile, archiveObject{}); err != nil {
		return fmt.Errorf("归档数据库快照: %w", err)
	}
	localCount, err := s.archiveLocalObjects(ctx, archive, objects.local)
	if err != nil {
		return fmt.Errorf("归档本地文件: %w", err)
	}
	for _, object := range objects.remote {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := objects.openRemote(ctx, object.StorageProvider, object.ObjectKey)
		if err != nil {
			return fmt.Errorf("读取远端文件 %s/%s: %w", object.StorageProvider, object.ObjectKey, err)
		}
		entry := path.Join("remote", object.StorageProvider, object.ObjectKey)
		if err := addArchiveFile(ctx, archive, entry, file, object); err != nil {
			return fmt.Errorf("归档远端文件 %s/%s: %w", object.StorageProvider, object.ObjectKey, err)
		}
	}
	manifest, err := archive.Create("manifest.json")
	if err != nil {
		return err
	}
	return json.NewEncoder(manifest).Encode(archiveManifest{
		FormatVersion: 1,
		CreatedAt:     createdAt,
		Driver:        driver,
		Database:      databaseEntry,
		Uploads:       localCount,
		RemoteObjects: len(objects.remote),
	})
}

func (s ArchiveSource) loadObjects(ctx context.Context, snapshot *gorm.DB) (archiveObjects, error) {
	objects := archiveObjects{local: make(map[string]archiveObject)}
	uniqueRemote := make(map[string]archiveObject)
	register := func(object archiveObject) error {
		object.StorageProvider = strings.ToLower(strings.TrimSpace(object.StorageProvider))
		object.ObjectKey = strings.TrimPrefix(strings.TrimSpace(object.ObjectKey), "/")
		if !validArchivePath(object.ObjectKey) {
			return errors.New("数据库包含非法存储对象路径")
		}
		switch object.StorageProvider {
		case "", "local":
			if _, exists := objects.local[object.ObjectKey]; !exists {
				objects.local[object.ObjectKey] = object
			}
		case "cloudflare-r2", "aliyun-oss":
			key := object.StorageProvider + "/" + object.ObjectKey
			if _, exists := uniqueRemote[key]; !exists {
				uniqueRemote[key] = object
			}
		default:
			return errors.New("数据库包含不受支持的文件存储类型")
		}
		return nil
	}

	// 先记录文件实体的大小和哈希，再补充旧版未绑定文件实体的图片记录。
	blobColumns := models.DocumentAttachmentBlobColumns
	var blobs []archiveObject
	if err := snapshot.WithContext(ctx).Model(&models.DocumentAttachmentBlob{}).
		Select(blobColumns.StorageProvider, blobColumns.ObjectKey, blobColumns.SizeBytes, blobColumns.ContentHashAlgo, blobColumns.ContentHash).
		Where(blobColumns.DeletedAt + " IS NULL").Find(&blobs).Error; err != nil {
		return archiveObjects{}, err
	}
	for _, blob := range blobs {
		if err := register(blob); err != nil {
			return archiveObjects{}, err
		}
	}
	imageColumns := models.DocumentImageAssetColumns
	var images []archiveObject
	if err := snapshot.WithContext(ctx).Model(&models.DocumentImageAsset{}).
		Select(imageColumns.StorageProvider, imageColumns.ObjectKey).
		Where(imageColumns.DeletedAt+" IS NULL").Where(imageColumns.Status+" <> ?", "deleted").
		Where(imageColumns.ObjectKey+" <> ?", "").Find(&images).Error; err != nil {
		return archiveObjects{}, err
	}
	for _, image := range images {
		if err := register(image); err != nil {
			return archiveObjects{}, err
		}
	}
	coverColumns := models.SpaceCoverAssetColumns
	var covers []archiveObject
	if err := snapshot.WithContext(ctx).Model(&models.SpaceCoverAsset{}).
		Select(coverColumns.ObjectKey, coverColumns.SizeBytes).
		Where(coverColumns.ObjectKey+" <> ?", "").Find(&covers).Error; err != nil {
		return archiveObjects{}, err
	}
	for _, cover := range covers {
		if err := register(cover); err != nil {
			return archiveObjects{}, err
		}
	}
	if len(uniqueRemote) == 0 {
		return objects, nil
	}
	if s.OpenRemoteObjects == nil {
		return archiveObjects{}, errors.New("远端文件读取未配置")
	}
	openRemote, err := s.OpenRemoteObjects(ctx, snapshot)
	if err != nil {
		return archiveObjects{}, err
	}
	if openRemote == nil {
		return archiveObjects{}, errors.New("远端文件读取器不可用")
	}
	objects.openRemote = openRemote
	keys := make([]string, 0, len(uniqueRemote))
	for key := range uniqueRemote {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		objects.remote = append(objects.remote, uniqueRemote[key])
	}
	return objects, nil
}

func (s ArchiveSource) archiveLocalObjects(ctx context.Context, archive *zip.Writer, expected map[string]archiveObject) (int, error) {
	uploadRoot := s.UploadRoot
	if uploadRoot == "" {
		uploadRoot = "uploads"
	}
	root, err := os.OpenRoot(uploadRoot)
	if errors.Is(err, fs.ErrNotExist) && len(expected) == 0 {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(key string, entry fs.DirEntry, walkErr error) error {
		if errors.Is(walkErr, fs.ErrNotExist) {
			// 清理任务可能同时删除未引用文件，引用文件则在遍历结束时统一校验。
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		if !validArchivePath(key) {
			return errors.New("本地上传目录包含非法归档路径")
		}
		file, err := root.Open(key)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := addArchiveFile(ctx, archive, "uploads/"+key, file, expected[key]); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		delete(expected, key)
		count++
		return nil
	})
	if err != nil {
		return count, err
	}
	if len(expected) > 0 {
		return count, fmt.Errorf("数据库快照引用的 %d 个本地文件缺失", len(expected))
	}
	return count, nil
}

func validArchivePath(value string) bool {
	return value != "." && fs.ValidPath(value) && !strings.ContainsAny(value, "\\:\x00")
}

func addArchiveFile(ctx context.Context, archive *zip.Writer, entryName string, file io.ReadCloser, object archiveObject) (resultErr error) {
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	if !validArchivePath(entryName) {
		return errors.New("非法归档路径")
	}
	entry, err := archive.Create(entryName)
	if err != nil {
		return err
	}
	var checksum hash.Hash
	if object.ContentHashAlgo == "sha256" && object.ContentHash != "" {
		checksum = sha256.New()
		entry = io.MultiWriter(entry, checksum)
	}
	reader := io.Reader(archiveContextReader{ctx: ctx, reader: file})
	if object.SizeBytes > 0 {
		reader = io.LimitReader(reader, object.SizeBytes+1)
	}
	size, err := io.Copy(entry, reader)
	if err != nil {
		return err
	}
	if object.SizeBytes > 0 && size != object.SizeBytes {
		return errors.New("文件大小与数据库快照不一致")
	}
	if checksum != nil && !strings.EqualFold(hex.EncodeToString(checksum.Sum(nil)), object.ContentHash) {
		return errors.New("文件哈希与数据库快照不一致")
	}
	return nil
}

type archiveContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r archiveContextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
