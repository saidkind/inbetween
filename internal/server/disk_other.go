//go:build !linux && !darwin && !windows

package server

import "errors"

func diskSpace(string) (int64, int64, error) {
	return 0, 0, errors.New("无法查询此平台的可用空间")
}
