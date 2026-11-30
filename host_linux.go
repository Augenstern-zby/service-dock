package main

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

func readHostSample() hostSample {
	sample := hostSample{cpu: linuxCPU(), memory: linuxMemory(), diskIO: linuxDiskIO(), net: linuxNetworkIO()}
	if load, err := os.ReadFile("/proc/loadavg"); err == nil {
		first, _, _ := strings.Cut(string(load), " ")
		if value, err := strconv.ParseFloat(first, 64); err == nil {
			sample.load = &value
		}
	}
	var disk syscall.Statfs_t
	if syscall.Statfs("/", &disk) == nil && disk.Blocks > 0 && disk.Bfree <= disk.Blocks {
		blockSize := uint64(disk.Bsize)
		if disk.Frsize > 0 {
			blockSize = uint64(disk.Frsize)
		}
		sample.disk = &spaceUsage{Used: (disk.Blocks - disk.Bfree) * blockSize, Total: disk.Blocks * blockSize}
	}
	return sample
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
