package common

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// ErrDiskCacheFull is returned when a disk cache write cannot reserve space
// within DiskCacheMaxSizeMB.
var ErrDiskCacheFull = errors.New("disk cache capacity exceeded")

const diskCacheRemovalQueueSize = 64

type diskCacheRemoval struct {
	file *os.File
	path string
	size int64
}

var diskCacheRemover struct {
	startOnce sync.Once
	queue     chan diskCacheRemoval
	mu        sync.Mutex
	cond      *sync.Cond
	pending   int
	started   atomic.Bool
}

func startDiskCacheRemover() {
	diskCacheRemover.startOnce.Do(func() {
		diskCacheRemover.queue = make(chan diskCacheRemoval, diskCacheRemovalQueueSize)
		diskCacheRemover.cond = sync.NewCond(&diskCacheRemover.mu)
		diskCacheRemover.started.Store(true)
		for range 2 {
			go diskCacheRemovalWorker()
		}
	})
}

func diskCacheRemovalWorker() {
	for removal := range diskCacheRemover.queue {
		removeDiskCacheFile(removal)
		diskCacheRemover.mu.Lock()
		diskCacheRemover.pending--
		if diskCacheRemover.pending == 0 {
			diskCacheRemover.cond.Broadcast()
		}
		diskCacheRemover.mu.Unlock()
	}
}

func removeDiskCacheFile(removal diskCacheRemoval) {
	_ = removal.file.Close()
	_ = os.Remove(removal.path)
	DecrementDiskFiles(removal.size)
}

func enqueueDiskCacheRemoval(removal diskCacheRemoval) {
	startDiskCacheRemover()
	diskCacheRemover.mu.Lock()
	diskCacheRemover.pending++
	diskCacheRemover.mu.Unlock()
	select {
	case diskCacheRemover.queue <- removal:
		return
	default:
		removeDiskCacheFile(removal)
		diskCacheRemover.mu.Lock()
		diskCacheRemover.pending--
		if diskCacheRemover.pending == 0 {
			diskCacheRemover.cond.Broadcast()
		}
		diskCacheRemover.mu.Unlock()
	}
}

// WaitForDiskCacheRemover waits until all deferred body-cache removals have
// closed their file handles and completed their unlink/accounting work.
func WaitForDiskCacheRemover() {
	if !diskCacheRemover.started.Load() {
		return
	}
	diskCacheRemover.mu.Lock()
	for diskCacheRemover.pending > 0 {
		diskCacheRemover.cond.Wait()
	}
	diskCacheRemover.mu.Unlock()
}

// DiskCacheType 磁盘缓存类型
type DiskCacheType string

const (
	DiskCacheTypeBody DiskCacheType = "body" // 请求体缓存
	DiskCacheTypeFile DiskCacheType = "file" // 文件数据缓存
)

// 统一的缓存目录名
const diskCacheDir = "new-api-body-cache"

// GetDiskCacheDir 获取统一的磁盘缓存目录
// 注意：每次调用都会重新计算，以响应配置变化
func GetDiskCacheDir() string {
	cachePath := GetDiskCachePath()
	if cachePath == "" {
		cachePath = os.TempDir()
	}
	return filepath.Join(cachePath, diskCacheDir)
}

// EnsureDiskCacheDir 确保缓存目录存在
func EnsureDiskCacheDir() error {
	dir := GetDiskCacheDir()
	return os.MkdirAll(dir, 0755)
}

// CreateDiskCacheFile 创建磁盘缓存文件
// cacheType: 缓存类型（body/file）
// 返回文件路径和文件句柄
func CreateDiskCacheFile(cacheType DiskCacheType) (string, *os.File, error) {
	dir := GetDiskCacheDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", nil, fmt.Errorf("failed to create cache directory: %w", err)
	}
	filename := fmt.Sprintf("%s-%s-%d.tmp", cacheType, uuid.New().String()[:8], time.Now().UnixNano())
	filePath := filepath.Join(dir, filename)

	file, err := os.OpenFile(filePath, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0600)
	if err != nil {
		return "", nil, fmt.Errorf("failed to create cache file: %w", err)
	}

	leased, err := tryDiskCacheLease(file)
	if err != nil || !leased {
		_ = file.Close()
		_ = os.Remove(filePath)
		if err == nil {
			err = fmt.Errorf("cache file already leased")
		}
		return "", nil, fmt.Errorf("failed to secure cache file: %w", err)
	}

	atomic.AddInt64(&diskCacheStats.DiskWrittenFiles, 1)
	return filePath, file, nil
}

// WriteDiskCacheFile 写入数据到磁盘缓存文件
// 返回文件路径
func WriteDiskCacheFile(cacheType DiskCacheType, data []byte) (string, error) {
	filePath, file, err := CreateDiskCacheFile(cacheType)
	if err != nil {
		return "", err
	}

	n, err := file.Write(data)
	recordDiskCacheBytesWritten(n)
	if err != nil {
		file.Close()
		os.Remove(filePath)
		return "", fmt.Errorf("failed to write cache file: %w", err)
	}

	if err := file.Close(); err != nil {
		os.Remove(filePath)
		return "", fmt.Errorf("failed to close cache file: %w", err)
	}

	return filePath, nil
}

// WriteReservedDiskCacheFile reserves space under DiskCacheMaxSizeMB, writes
// data to a new cache file, and accounts for the active file. On success, the
// caller must invoke release once when removing the file. If the reservation
// is refused, it returns ErrDiskCacheFull without creating a file. On failure
// after reservation, it releases the reserved bytes and removes any partial file.
func WriteReservedDiskCacheFile(cacheType DiskCacheType, data []byte) (filePath string, release func(), err error) {
	size := int64(len(data))
	if !reserveDiskCacheBytes(size) {
		return "", nil, ErrDiskCacheFull
	}
	filePath, file, err := CreateDiskCacheFile(cacheType)
	if err != nil {
		releaseDiskCacheBytes(size)
		return "", nil, err
	}
	cleanup := func(err error) (string, func(), error) {
		releaseDiskCacheBytes(size)
		_ = file.Close()
		_ = os.Remove(filePath)
		return "", nil, err
	}

	n, err := writeDiskStorageFile(file, data)
	recordDiskCacheBytesWritten(n)
	if err != nil {
		return cleanup(fmt.Errorf("failed to write cache file: %w", err))
	}
	if n != len(data) {
		return cleanup(io.ErrShortWrite)
	}
	if err := file.Close(); err != nil {
		releaseDiskCacheBytes(size)
		_ = os.Remove(filePath)
		return "", nil, fmt.Errorf("failed to close cache file: %w", err)
	}

	incrementDiskFileCount()
	var released atomic.Bool
	release = func() {
		if released.CompareAndSwap(false, true) {
			DecrementDiskFiles(size)
		}
	}
	return filePath, release, nil
}

// ReadDiskCacheFile 读取磁盘缓存文件
func ReadDiskCacheFile(filePath string) ([]byte, error) {
	return os.ReadFile(filePath)
}

// ReadDiskCacheFileString 读取磁盘缓存文件为字符串
func ReadDiskCacheFileString(filePath string) (string, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// RemoveDiskCacheFile 删除磁盘缓存文件
func RemoveDiskCacheFile(filePath string) error {
	return os.Remove(filePath)
}

// CleanupOldDiskCacheFiles removes old unleased cache files. Active storage
// owns its live usage counters and decrements them when it closes, not here.
func CleanupOldDiskCacheFiles(maxAge time.Duration) error {
	dir := GetDiskCacheDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".tmp") ||
			(!strings.HasPrefix(name, string(DiskCacheTypeBody)+"-") && !strings.HasPrefix(name, string(DiskCacheTypeFile)+"-")) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(dir, name)
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		leased, err := tryDiskCacheLease(file)
		if err != nil || !leased {
			_ = file.Close()
			continue
		}
		// Windows requires the handle to be closed before unlinking. Only
		// creation can make an active lease, and creators use unique filenames.
		_ = file.Close()
		_ = os.Remove(path)
	}
	return nil
}

// GetDiskCacheInfo 获取磁盘缓存目录信息
func GetDiskCacheInfo() (fileCount int, totalSize int64, err error) {
	dir := GetDiskCacheDir()

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		fileCount++
		totalSize += info.Size()
	}
	return fileCount, totalSize, nil
}

// ShouldUseDiskCache 判断是否应该使用磁盘缓存
func ShouldUseDiskCache(dataSize int64) bool {
	if !IsDiskCacheEnabled() {
		return false
	}
	threshold := GetDiskCacheThresholdBytes()
	if dataSize < threshold {
		return false
	}
	return IsDiskCacheAvailable(dataSize)
}
