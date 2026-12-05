package metrics

import (
	"testing"

	"github.com/shirou/gopsutil/v4/disk"
)

func TestStorageKeepsWhatAUserWouldRecognise(t *testing.T) {
	for _, c := range []struct {
		p    disk.PartitionStat
		want bool
	}{
		{disk.PartitionStat{Mountpoint: "/", Fstype: "apfs", Opts: []string{"ro", "journaled", "local"}}, true},
		{disk.PartitionStat{Mountpoint: "/System/Volumes/Data", Fstype: "apfs", Opts: []string{"nobrowse", "journaled", "local"}}, false},
		{disk.PartitionStat{Mountpoint: "/private/var/run/com.apple.security.cryptexd/mnt/com.apple.iPhoneOS.SimulatorRuntime-v24.2", Fstype: "apfs", Opts: []string{"ro", "nobrowse", "local"}}, false},
		{disk.PartitionStat{Mountpoint: "/Volumes/Outpost", Fstype: "apfs", Opts: []string{"ro", "nosuid", "local"}}, false},
		{disk.PartitionStat{Mountpoint: "/Volumes/Backup", Fstype: "apfs", Opts: []string{"journaled", "local"}}, true},
		{disk.PartitionStat{Mountpoint: "/Volumes/share", Fstype: "nfs", Opts: []string{"ro", "nodev"}}, true},
		{disk.PartitionStat{Mountpoint: "/home", Fstype: "ext4", Opts: []string{"rw", "relatime"}}, true},
		{disk.PartitionStat{Mountpoint: "/data", Fstype: "ext4", Opts: []string{"ro", "relatime"}}, true},
		{disk.PartitionStat{Mountpoint: "/snap/core/1", Fstype: "squashfs", Opts: []string{"ro"}}, false},
		{disk.PartitionStat{Mountpoint: "/run", Fstype: "tmpfs", Opts: []string{"rw"}}, false},
	} {
		if got := storage(c.p); got != c.want {
			t.Errorf("storage(%s) = %v, want %v", c.p.Mountpoint, got, c.want)
		}
	}
}
