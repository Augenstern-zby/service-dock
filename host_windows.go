package main

import (
	"path/filepath"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimes     = kernel32.NewProc("GetSystemTimes")
	globalMemoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	getIfEntry2        = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetIfEntry2")
	pdh                = windows.NewLazySystemDLL("pdh.dll")
	pdhOpenQuery       = pdh.NewProc("PdhOpenQueryW")
	pdhAddCounter      = pdh.NewProc("PdhAddEnglishCounterW")
	pdhCollect         = pdh.NewProc("PdhCollectQueryData")
	pdhReadCounter     = pdh.NewProc("PdhGetRawCounterValue")
	pdhCloseQuery      = pdh.NewProc("PdhCloseQuery")
)

type memoryStatusEx struct {
	length, load                     uint32
	totalPhysical, availablePhysical uint64
	totalPage, availablePage         uint64
	totalVirtual, availableVirtual  uint64
	availableExtendedVirtual         uint64
}

type pdhRawCounter struct {
	status              uint32
	timestamp           windows.Filetime
	first, second       int64
	multiCount          uint32
}

func readHostSample() hostSample {
	sample := hostSample{net: windowsNetworkIO()}
	var idle, kernel, user windows.Filetime
	if ok, _, _ := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); ok != 0 {
		total := fileTimeTicks(kernel) + fileTimeTicks(user)
		sample.cpu = &hostCounters{total, total - fileTimeTicks(idle)}
	}
	var memory memoryStatusEx
	memory.length = uint32(unsafe.Sizeof(memory))
	if ok, _, _ := globalMemoryStatus.Call(uintptr(unsafe.Pointer(&memory))); ok != 0 && memory.totalPhysical > 0 && memory.availablePhysical <= memory.totalPhysical {
		sample.memory = &spaceUsage{Used: memory.totalPhysical - memory.availablePhysical, Total: memory.totalPhysical}
	}
	if dir, err := windows.GetSystemDirectory(); err == nil {
		volume, _ := windows.UTF16PtrFromString(filepath.VolumeName(dir) + `\`)
		var total, free uint64
		if windows.GetDiskFreeSpaceEx(volume, nil, &total, &free) == nil && total > 0 && free <= total {
			sample.disk = &spaceUsage{Used: total - free, Total: total}
		}
	}
	sample.load, sample.diskIO = windowsPerformance()
	return sample
}

func fileTimeTicks(value windows.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

func windowsNetworkIO() map[string]hostCounters {
	interfaces, err := activeHostInterfaces()
	if err != nil {
		return nil
	}
	counters := make(map[string]hostCounters)
	for _, iface := range interfaces {
		row := windows.MibIfRow2{InterfaceIndex: uint32(iface.Index)}
		if status, _, _ := getIfEntry2.Call(uintptr(unsafe.Pointer(&row))); status == 0 {
			counters[strconv.Itoa(iface.Index)] = hostCounters{row.InOctets, row.OutOctets}
		}
	}
	if len(interfaces) > 0 && len(counters) == 0 {
		return nil
	}
	return counters
}

func windowsPerformance() (*float64, map[string]hostCounters) {
	var query uintptr
	if status, _, _ := pdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&query))); status != 0 {
		return nil, nil
	}
	defer pdhCloseQuery.Call(query)
	paths := [...]string{`\System\Processor Queue Length`, `\PhysicalDisk(_Total)\Disk Read Bytes/sec`, `\PhysicalDisk(_Total)\Disk Write Bytes/sec`}
	var counters [len(paths)]uintptr
	for index, path := range paths {
		name, _ := windows.UTF16PtrFromString(path)
		if status, _, _ := pdhAddCounter.Call(query, uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&counters[index]))); status != 0 {
			counters[index] = 0
		}
	}
	if status, _, _ := pdhCollect.Call(query); status != 0 {
		return nil, nil
	}
	var values [len(paths)]int64
	for index, counter := range counters {
		var value pdhRawCounter
		values[index] = -1
		if counter != 0 {
			// The disk rate counters expose cumulative bytes as their raw FirstValue.
			if status, _, _ := pdhReadCounter.Call(counter, 0, uintptr(unsafe.Pointer(&value))); status == 0 && value.status <= 1 {
				values[index] = value.first
			}
		}
	}
	var load *float64
	if values[0] >= 0 {
		queue := float64(values[0])
		load = &queue
	}
	if values[1] < 0 || values[2] < 0 {
		return load, nil
	}
	return load, map[string]hostCounters{"_Total": {uint64(values[1]), uint64(values[2])}}
}
