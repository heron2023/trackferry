package privs

import (
	"errors"
	"fmt"
	"strconv"
)

// Windows builds are only used to compile and test the patch on a workstation; the
// container runs Linux. Identity is kept identical so its tests still apply.
const DefaultID = 10001

// ErrCannotDrop means the container is root without the means to stop being it.
var ErrCannotDrop = errors.New("以 root 启动，但不能切换到普通身份")

// Identity reads PUID and PGID. Root is not accepted.
func Identity(get func(string) string) (uid, gid int, err error) {
	if uid, err = id("PUID", get("PUID")); err != nil {
		return 0, 0, err
	}
	gid, err = id("PGID", get("PGID"))
	return uid, gid, err
}

func id(name, v string) (int, error) {
	if v == "" {
		return DefaultID, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > 1<<31-2 {
		return 0, fmt.Errorf("%s=%q 不对，要写大于 0 的数字，例如 1000", name, v)
	}
	return n, nil
}

// Drop is a no-op outside the Linux container.
func Drop(...string) error { return nil }
