//go:build !linux && !darwin && !windows

package openurl

import (
	"errors"
	"net"
)

var errUnsupported = errors.New("login links need Linux or macOS")

func peerPID(net.Conn) (int, error) { return 0, errUnsupported }

func procParent(int) (int, uint64, error) { return 0, 0, errUnsupported }

// FindByEnv is not available here.
func FindByEnv(string, string) []int { return nil }
