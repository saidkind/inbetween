package server

import "golang.org/x/sys/windows"

func diskSpace(path string) (int64, int64, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var available, total, free uint64
	err = windows.GetDiskFreeSpaceEx(name, &available, &total, &free)
	return int64(total), int64(available), err
}
