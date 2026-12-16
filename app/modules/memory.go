package modules

import "runtime/metrics"

// MemoryBytes returns the total memory mapped by the Go runtime and the
// memory of live and unswept heap objects.
func MemoryBytes() (total, heap uint64) {
	samples := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
	}
	metrics.Read(samples)
	if samples[0].Value.Kind() == metrics.KindUint64 {
		total = samples[0].Value.Uint64()
	}
	if samples[1].Value.Kind() == metrics.KindUint64 {
		heap = samples[1].Value.Uint64()
	}
	return total, heap
}
