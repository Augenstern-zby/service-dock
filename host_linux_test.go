package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxPhysicalDiskUsage(t *testing.T) {
	sys := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		file := filepath.Join(sys, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(path, target string) {
		t.Helper()
		file := filepath.Join(sys, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(sys, target), file); err != nil {
			t.Fatal(err)
		}
	}

	write("block/nvme0n1/device/model", "SSD")
	write("block/nvme0n1/size", "1000\n")
	write("block/nvme0n1/nvme0n1p1/partition", "1\n")
	write("block/nvme0n1/nvme0n1p2/partition", "2\n")
	write("block/sdb/device/model", "HDD")
	write("block/sdb/size", "2000\n")
	write("block/sdc/device/model", "HDD")
	write("block/sdc/size", "3000\n")
	write("block/loop0/size", "100\n")
	link("dev/block/259:1", "block/nvme0n1/nvme0n1p1")
	link("dev/block/259:2", "block/nvme0n1/nvme0n1p2")
	link("dev/block/8:16", "block/sdb")
	link("dev/block/7:0", "block/loop0")
	link("dev/block/253:0", "block/dm-0")
	link("block/dm-0/slaves/nvme0n1p2", "block/nvme0n1/nvme0n1p2")
	link("dev/block/253:1", "block/dm-1")
	link("block/dm-1/slaves/sdb", "block/sdb")
	link("block/dm-1/slaves/sdc", "block/sdc")

	mounts := `36 25 253:0 / / rw - ext4 /dev/mapper/root rw
37 36 259:1 / /boot/efi rw - vfat /dev/nvme0n1p1 rw
38 36 259:1 / /efi-copy rw - vfat /dev/disk/by-label/EFI rw
39 36 8:16 / /mnt/额外　空间\040盘 rw - xfs /dev/sdb rw
40 36 7:0 / /snap/core/1 ro - squashfs /dev/loop0 ro
41 36 0:45 / /mnt/remote rw - nfs host:/export rw
42 36 0:27 / /dev/shm rw - tmpfs tmpfs rw
`
	usedBytes := func(path string) (uint64, bool) {
		bytes, ok := map[string]uint64{"/": 6000, "/boot/efi": 1000, "/mnt/额外　空间 盘": 9000, "/archive": 5000}[path]
		if !ok {
			t.Errorf("unexpected capacity lookup for %q", path)
		}
		return bytes, ok
	}
	check := func(disks []diskUsage, want map[string]uint64) {
		t.Helper()
		totals := map[string]uint64{"/dev/nvme0n1": 1000 * 512, "/dev/sdb": 2000 * 512, "/dev/sdc": 3000 * 512}
		if len(disks) != len(totals) {
			t.Fatalf("disks = %+v, want %d physical devices", disks, len(totals))
		}
		for _, disk := range disks {
			if disk.Total != totals[disk.Path] {
				t.Errorf("%s total = %d, want %d", disk.Path, disk.Total, totals[disk.Path])
			}
			used, known := want[disk.Path]
			if known && (disk.Used == nil || *disk.Used != used) || !known && disk.Used != nil {
				t.Errorf("%s used = %v, want %d (known=%v)", disk.Path, disk.Used, used, known)
			}
		}
	}
	check(linuxDiskUsage(sys, mounts, usedBytes), map[string]uint64{"/dev/nvme0n1": 7000, "/dev/sdb": 9000})
	mounts += "43 36 253:1 / /archive rw - ext4 /dev/mapper/archive rw\n"
	check(linuxDiskUsage(sys, mounts, usedBytes), map[string]uint64{"/dev/nvme0n1": 7000})
}
