package cache

import "errors"

// free is not available on Windows; the cache simply stops trying to keep a disk limit.
func free(dir string) (int64, error) {
	return 0, errors.New("Windows 上不查询磁盘剩余空间")
}
