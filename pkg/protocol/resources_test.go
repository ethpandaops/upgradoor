package protocol

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Use% as df shows it: against used plus available, rounded up.
func TestDiskUsedPercent(t *testing.T) {
	for _, tt := range []struct {
		d    DiskStats
		want int
	}{
		{DiskStats{Total: 100, Used: 50, Available: 45}, 53}, // 5 reserved blocks
		{DiskStats{Total: 100, Used: 50, Available: 50}, 50},
		{DiskStats{Total: 1000, Used: 1, Available: 999}, 1},
		{DiskStats{Total: 100, Used: 95, Available: 0}, 100},
		{DiskStats{Total: 8 << 40, Used: 7 << 40, Available: 1 << 40}, 88},
	} {
		got, ok := tt.d.UsedPercent()
		assert.True(t, ok)
		assert.Equal(t, tt.want, got, "%+v", tt.d)
	}

	_, ok := DiskStats{Total: 100}.UsedPercent()
	assert.False(t, ok)
}
