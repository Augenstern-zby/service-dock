package main

import (
	"encoding/binary"
	"strconv"
	"strings"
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
	totalVirtual, availableVirtual   uint64
	availableExtendedVirtual         uint64
}

type pdhRawCounter struct {
	status        uint32
	timestamp     windows.Filetime
	first, second int64
	multiCount    uint32
}

func readHostSample() hostSample {
	sample := hostSample{disks: windowsDisks(), net: windowsNetworkIO()}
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
	sample.load, sample.diskIO = windowsPerformance()
	return sample
}

func windowsDisks() []diskUsage {
	physical := make(map[uint32]*diskUsage)
	for _, name := range windowsPhysicalDriveNames() {
		number, err := strconv.ParseUint(strings.TrimPrefix(name, "PhysicalDrive"), 10, 32)
		if err != nil {
			continue
		}
		if size := windowsPhysicalDriveSize(`\\.\` + name); size > 0 {
			physical[uint32(number)] = &diskUsage{Path: name, Total: size}
		}
	}
	if len(physical) > 0 {
		windowsReadVolumes(physical)
	}
	disks := make([]diskUsage, 0, len(physical))
	for _, disk := range physical {
		disks = append(disks, *disk)
	}
	return disks
}

func windowsPhysicalDriveNames() []string {
	for size := 4096; size <= 1<<20; size *= 2 {
		buffer := make([]uint16, size)
		n, err := windows.QueryDosDevice(nil, &buffer[0], uint32(len(buffer)))
		if err == windows.ERROR_INSUFFICIENT_BUFFER {
			continue
		}
		if err != nil || n > uint32(len(buffer)) {
			return nil
		}
		var names []string
		start := 0
		for end, value := range buffer[:n] {
			if value == 0 {
				name := windows.UTF16ToString(buffer[start:end])
				if strings.HasPrefix(name, "PhysicalDrive") {
					names = append(names, name)
				}
				start = end + 1
			}
		}
		return names
	}
	return nil
}

func windowsOpenDiskDevice(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func windowsPhysicalDriveSize(path string) uint64 {
	const (
		ioctlStorageQueryProperty = 0x002d1400
		ioctlDiskGetGeometryEx    = 0x000700a0
	)
	handle, err := windowsOpenDiskDevice(path)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(handle)
	var returned uint32
	var descriptor [1024]byte
	var query [12]byte // StorageDeviceProperty, PropertyStandardQuery.
	if windows.DeviceIoControl(handle, ioctlStorageQueryProperty, &query[0], uint32(len(query)), &descriptor[0], uint32(len(descriptor)), &returned, nil) != nil || returned < 32 {
		return 0
	}
	const (
		busISCSI             = 9
		busVirtual           = 14
		busFileBackedVirtual = 15
		busSpaces            = 16
		busNVMeOF            = 20
	)
	switch binary.LittleEndian.Uint32(descriptor[28:32]) { // STORAGE_DEVICE_DESCRIPTOR.BusType
	case busISCSI, busVirtual, busFileBackedVirtual, busSpaces, busNVMeOF:
		return 0
	}
	var geometry [256]byte
	if windows.DeviceIoControl(handle, ioctlDiskGetGeometryEx, nil, 0, &geometry[0], uint32(len(geometry)), &returned, nil) != nil || returned < 32 {
		return 0
	}
	size := binary.LittleEndian.Uint64(geometry[24:32]) // DISK_GEOMETRY_EX.DiskSize
	if int64(size) <= 0 {
		return 0
	}
	return size
}

func windowsReadVolumes(physical map[uint32]*diskUsage) {
	var volume [windows.MAX_PATH]uint16
	search, err := windows.FindFirstVolume(&volume[0], uint32(len(volume)))
	if err != nil {
		return
	}
	defer windows.FindVolumeClose(search)
	for ; err == nil; err = windows.FindNextVolume(search, &volume[0], uint32(len(volume))) {
		var total, free uint64
		if windows.GetDiskFreeSpaceEx(&volume[0], nil, &total, &free) != nil || total == 0 || free > total {
			continue
		}
		path := strings.TrimSuffix(windows.UTF16ToString(volume[:]), `\`)
		numbers := windowsVolumeDisks(path)
		owners := make(map[*diskUsage]struct{})
		for number := range numbers {
			if disk := physical[number]; disk != nil {
				owners[disk] = struct{}{}
			}
		}
		addDiskUsage(owners, total-free, len(numbers) == 1)
	}
}

func windowsVolumeDisks(path string) map[uint32]struct{} {
	const ioctlVolumeGetDiskExtents = 0x00560000
	const header, extent = 8, 24 // Windows amd64/arm64 VOLUME_DISK_EXTENTS layout.
	handle, err := windowsOpenDiskDevice(path)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(handle)
	var returned uint32
	data := make([]byte, header+extent)
	for {
		err := windows.DeviceIoControl(handle, ioctlVolumeGetDiskExtents, nil, 0, &data[0], uint32(len(data)), &returned, nil)
		count := binary.LittleEndian.Uint32(data[:4])
		switch err {
		case nil:
			if returned < header || count > (returned-header)/extent || returned > uint32(len(data)) {
				return nil
			}
			disks := make(map[uint32]struct{})
			for index := uint32(0); index < count; index++ {
				offset := header + index*extent
				disks[binary.LittleEndian.Uint32(data[offset:])] = struct{}{}
			}
			return disks
		case windows.ERROR_MORE_DATA:
			if count <= uint32((len(data)-header)/extent) || count > 1<<16 {
				return nil
			}
			data = make([]byte, header+int(count)*extent)
		default:
			return nil
		}
	}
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
