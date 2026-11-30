package main

import (
	"net"
	"runtime"
	"sync"
	"time"
)

type spaceUsage struct {
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

// The pair holds total/busy CPU ticks, read/write bytes, or received/sent bytes.
type hostCounters struct{ first, second uint64 }

type hostSample struct {
	load         *float64
	cpu          *hostCounters
	memory, disk *spaceUsage
	diskIO, net  map[string]hostCounters
}

type hostStats struct {
	Platform  string      `json:"platform"`
	CPUs      int         `json:"cpus"`
	Load      *float64    `json:"load"`
	CPU       *float64    `json:"cpu"`
	Memory    *spaceUsage `json:"memory"`
	Disk      *spaceUsage `json:"disk"`
	DiskRead  *float64    `json:"diskRead"`
	DiskWrite *float64    `json:"diskWrite"`
	Download  *float64    `json:"download"`
	Upload    *float64    `json:"upload"`
}

type hostMonitor struct {
	mu       sync.Mutex
	last     time.Time
	previous hostSample
	cached   hostStats
}

func (m *hostMonitor) stats() hostStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	gap := now.Sub(m.last)
	if gap < time.Second {
		return m.cached
	}
	sample := readHostSample()
	stats := hostStats{
		Platform: runtime.GOOS, CPUs: runtime.NumCPU(),
		Load: sample.load, Memory: sample.memory, Disk: sample.disk,
	}
	if gap <= 6*time.Second {
		stats.CPU = cpuPercent(m.previous.cpu, sample.cpu)
		stats.DiskRead, stats.DiskWrite = counterRates(m.previous.diskIO, sample.diskIO, gap.Seconds())
		stats.Download, stats.Upload = counterRates(m.previous.net, sample.net, gap.Seconds())
	}
	m.last, m.previous, m.cached = now, sample, stats
	return stats
}

func cpuPercent(previous, current *hostCounters) *float64 {
	if previous == nil || current == nil || current.first <= previous.first || current.second < previous.second {
		return nil
	}
	total, busy := current.first-previous.first, current.second-previous.second
	if busy > total {
		return nil
	}
	percent := float64(busy) / float64(total) * 100
	return &percent
}

func counterRates(previous, current map[string]hostCounters, seconds float64) (*float64, *float64) {
	if previous == nil || current == nil {
		return nil, nil
	}
	var first, second float64
	matched := len(previous) == 0 && len(current) == 0
	for name, next := range current {
		last, ok := previous[name]
		if !ok || next.first < last.first || next.second < last.second {
			continue
		}
		matched = true
		first += float64(next.first-last.first) / seconds
		second += float64(next.second-last.second) / seconds
	}
	if !matched {
		return nil, nil
	}
	return &first, &second
}

func activeHostInterfaces() ([]net.Interface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	active := interfaces[:0]
	for _, iface := range interfaces {
		if iface.Flags&(net.FlagUp|net.FlagLoopback) == net.FlagUp {
			active = append(active, iface)
		}
	}
	return active, nil
}
