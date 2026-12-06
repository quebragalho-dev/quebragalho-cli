package filelock

import (
	"os"
)

func TryLockExclusive(file *os.File) (bool, error) {
	return tryLockExclusive(file)
}

func Unlock(file *os.File) error {
	return unlock(file)
}
