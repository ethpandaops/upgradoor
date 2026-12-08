package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/ethpandaops/upgradoor/pkg/agent/local"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

func TestPrintStatus(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	st := &local.Status{
		Host: "snap-1", Network: "core-infra", Group: "snapshotter", Version: "v1", At: at,
		Busy: []protocol.BusyState{
			{Name: "snapshot", Busy: true, Reason: "snapshot running"},
			{Name: "idle"},
			{Name: "broken", Busy: true, Error: "exit status 2"},
		},
		Checks: []protocol.CheckResult{
			{Name: "api", Healthy: true},
			{Name: "disk", Error: "92% used"},
		},
	}

	var out bytes.Buffer

	printStatus(&out, st)
	assert.Equal(t, "host snap-1 (core-infra, group snapshotter), agent v1, looked at 10:00:00\n"+
		"hold: none\n"+
		"busy: snapshot: snapshot running\n"+
		"busy: broken: exit status 2\n"+
		"needs: none\n"+
		"check: api: ok\n"+
		"check: disk: 92% used\n", out.String())

	out.Reset()

	st.Group, st.Busy, st.Checks = "", nil, nil
	printStatus(&out, st)
	assert.Equal(t, "host snap-1 (core-infra), agent v1, looked at 10:00:00\nhold: none\nneeds: none\n",
		out.String())
}
