package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func readHostSample() hostSample {
	sample := hostSample{cpu: linuxCPU(), memory: linuxMemory(), disks: linuxDisks(), diskIO: linuxDiskIO(), net: linuxNetworkIO()}
	if load, err := os.ReadFile("/proc/loadavg"); err == nil {
		first, _, _ := strings.Cut(string(load), " ")
		if value, err := strconv.ParseFloat(first, 64); err == nil {
			sample.load = &value
		}
	}
	return sample
}

func linuxDisks() []diskUsage {
	data, _ := os.ReadFile("/proc/self/mountinfo")
	return linuxDiskUsage("/sys", string(data), linuxUsedBytes)
}

func linuxDiskUsage(sys string, mountinfo string, usedBytes func(string) (uint64, bool)) []diskUsage {
	devices, _ := os.ReadDir(filepath.Join(sys, "block"))
	physical := make(map[string]*diskUsage)
	for _, device := range devices {
		name := device.Name()
		path := filepath.Join(sys, "block", name)
		if _, err := os.Stat(filepath.Join(path, "device")); err != nil || strings.HasPrefix(name, "sr") {
			continue
		}
		size, _ := os.ReadFile(filepath.Join(path, "size"))
		sectors, err := strconv.ParseUint(strings.TrimSpace(string(size)), 10, 64)
		if err == nil && sectors > 0 && sectors <= ^uint64(0)/512 {
			physical[name] = &diskUsage{Path: "/dev/" + name, Total: sectors * 512}
		}
	}
	for _, mount := range linuxDiskMounts(sys, mountinfo) {
		owners := make(map[*diskUsage]struct{})
		complete := true
		for _, device := range mount.devices {
			if !linuxDiskOwners(device, physical, owners) {
				complete = false
			}
		}
		if len(owners) > 0 {
			used, ok := usedBytes(mount.path)
			if ok {
				addDiskUsage(owners, used, complete)
			}
		}
	}
	disks := make([]diskUsage, 0, len(physical))
	for _, disk := range physical {
		disks = append(disks, *disk)
	}
	return disks
}

func linuxUsedBytes(path string) (uint64, bool) {
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) != nil || fs.Blocks == 0 || fs.Bfree > fs.Blocks {
		return 0, false
	}
	blockSize := fs.Frsize
	if blockSize <= 0 {
		blockSize = fs.Bsize
	}
	if blockSize <= 0 || fs.Blocks-fs.Bfree > ^uint64(0)/uint64(blockSize) {
		return 0, false
	}
	return (fs.Blocks - fs.Bfree) * uint64(blockSize), true
}

type linuxDiskMount struct {
	path     string
	devices  []string
	priority int
}

func linuxDiskMounts(sys, data string) map[string]linuxDiskMount {
	mounts := make(map[string]linuxDiskMount)
	btrfs, _ := filepath.Glob(filepath.Join(sys, "fs", "btrfs", "*", "devices"))
	btrfsDevices := make(map[string]string)
	for _, group := range btrfs {
		devices, _ := os.ReadDir(group)
		for _, device := range devices {
			btrfsDevices[device.Name()] = group
		}
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(data, "\n") {
		before, after, _ := strings.Cut(line, " - ")
		fields, filesystem := strings.Split(before, " "), strings.Split(after, " ")
		if len(fields) < 6 || len(filesystem) < 3 {
			continue
		}
		path, source := unescape.Replace(fields[4]), unescape.Replace(filesystem[1])
		device := filepath.Join(sys, "dev", "block", fields[2])
		if strings.HasPrefix(fields[2], "0:") && strings.HasPrefix(source, "/dev/") {
			resolved, err := filepath.EvalSymlinks(source)
			if err == nil {
				device = filepath.Join(sys, "class", "block", filepath.Base(resolved))
			}
		}
		if strings.HasPrefix(fields[2], "7:") || strings.HasPrefix(source, "/dev/loop") {
			continue
		}
		device, err := filepath.EvalSymlinks(device)
		if err != nil {
			continue
		}
		key, devices := device, []string{device}
		if group := btrfsDevices[filepath.Base(device)]; filesystem[0] == "btrfs" && group != "" {
			key = group
			devices, _ = filepath.Glob(filepath.Join(group, "*"))
		}
		// Prefer the system root and whole filesystem mounts over bind-mounted subdirectories.
		candidate := linuxDiskMount{path: path, devices: devices}
		if path == "/" {
			candidate.priority = 2
		} else if fields[3] == "/" {
			candidate.priority = 1
		}
		current, exists := mounts[key]
		if !exists || candidate.priority > current.priority || candidate.priority == current.priority && path < current.path {
			mounts[key] = candidate
		}
	}
	return mounts
}

func linuxDiskOwners(device string, physical map[string]*diskUsage, owners map[*diskUsage]struct{}) bool {
	path, err := filepath.EvalSymlinks(device)
	if err != nil {
		return false
	}
	if disk := physical[filepath.Base(path)]; disk != nil {
		owners[disk] = struct{}{}
		return true
	}
	if _, err := os.Stat(filepath.Join(path, "partition")); err == nil {
		return linuxDiskOwners(filepath.Dir(path), physical, owners)
	}
	slaves := filepath.Join(path, "slaves")
	// shortcut: sysfs gives device ownership, query the volume manager when thin pools or snapshots need exclusive block counts.
	devices, _ := os.ReadDir(slaves)
	complete := len(devices) > 0
	for _, device := range devices {
		if !linuxDiskOwners(filepath.Join(slaves, device.Name()), physical, owners) {
			complete = false
		}
	}
	return complete
}

func linuxCPU() *hostCounters {
	data, _ := os.ReadFile("/proc/stat")
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return nil
	}
	counters := hostCounters{}
	// Guest time is already counted in user and nice time.
	for index, field := range fields[1:9] {
		ticks, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return nil
		}
		counters.first += ticks
		if index != 3 && index != 4 { // idle, iowait
			counters.second += ticks
		}
	}
	return &counters
}

func linuxMemory() *spaceUsage {
	data, _ := os.ReadFile("/proc/meminfo")
	var total, available uint64
	var foundAvailable bool
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total, _ = strconv.ParseUint(fields[1], 10, 64)
		case "MemAvailable:":
			value, err := strconv.ParseUint(fields[1], 10, 64)
			available, foundAvailable = value, err == nil
		}
	}
	if total == 0 || !foundAvailable || available > total {
		return nil
	}
	return &spaceUsage{Used: (total - available) * 1024, Total: total * 1024}
}

func linuxDiskIO() map[string]hostCounters {
	data, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return nil
	}
	counters := make(map[string]hostCounters)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		name := fields[2]
		// Use whole hardware-backed devices so partitions and mapped volumes aren't counted twice.
		if _, err := os.Stat("/sys/block/" + name + "/device"); err != nil {
			continue
		}
		read, readErr := strconv.ParseUint(fields[5], 10, 64)
		written, writeErr := strconv.ParseUint(fields[9], 10, 64)
		if readErr == nil && writeErr == nil {
			counters[name] = hostCounters{read * 512, written * 512}
		}
	}
	if len(counters) == 0 {
		return nil
	}
	return counters
}

func linuxNetworkIO() map[string]hostCounters {
	interfaces, err := activeHostInterfaces()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return nil
	}
	active := make(map[string]bool)
	for _, iface := range interfaces {
		active[iface.Name] = true
	}
	counters := make(map[string]hostCounters)
	for _, line := range strings.Split(string(data), "\n") {
		name, stats, _ := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !active[name] {
			continue
		}
		fields := strings.Fields(stats)
		if len(fields) < 9 {
			continue
		}
		received, receiveErr := strconv.ParseUint(fields[0], 10, 64)
		sent, sendErr := strconv.ParseUint(fields[8], 10, 64)
		if receiveErr == nil && sendErr == nil {
			counters[name] = hostCounters{received, sent}
		}
	}
	if len(interfaces) > 0 && len(counters) == 0 {
		return nil
	}
	return counters
}
