package work

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgressEveryTwentieth(t *testing.T) {
	log, buf := newLog(t)
	p := NewProgress(context.Background(), log, "reindex", 100)
	for range 100 {
		p.Done(1)
	}
	all := lines(t, buf)
	require.Len(t, all, 20)
	want(t, all[0], "event_name", "job.progress")
	want(t, all[0], "job.name", "reindex")
	want(t, all[0], "job.id", p.ID())
	want(t, all[0], "job.items_done", "5")
	want(t, all[0], "job.items_total", "100")
	want(t, all[19], "job.items_done", "100")
	assert.Len(t, p.ID(), 26, "job.id is not a ULID")
}

func TestProgressLastItemAlwaysWritten(t *testing.T) {
	log, buf := newLog(t)
	p := NewProgress(context.Background(), log, "x", 7)
	p.Done(3)
	p.Done(4)
	all := lines(t, buf)
	require.Len(t, all, 2)
	want(t, all[1], "job.items_done", "7")
}

func TestProgressSmallTotalEveryItem(t *testing.T) {
	log, buf := newLog(t)
	p := NewProgress(context.Background(), log, "x", 3)
	p.Done(1)
	p.Done(1)
	p.Done(1)
	assert.Len(t, lines(t, buf), 3)
}

func TestProgressUnknownTotalByTimeOnly(t *testing.T) {
	log, buf := newLog(t)
	p := NewProgress(context.Background(), log, "x", 0)
	now := time.Now()
	p.now = func() time.Time { return now }
	for range 50 {
		p.Done(1)
	}
	require.Empty(t, lines(t, buf), "lines before the interval")
	now = now.Add(ProgressInterval)
	p.Done(1)
	all := lines(t, buf)
	require.Len(t, all, 1)
	want(t, all[0], "job.items_done", "51")
	absent(t, all[0], "job.items_total")
}

func TestProgressIntervalWithTotal(t *testing.T) {
	log, buf := newLog(t)
	p := NewProgress(context.Background(), log, "x", 1000)
	now := time.Now()
	p.now = func() time.Time { return now }
	p.Done(1)
	now = now.Add(ProgressInterval)
	p.Done(1)
	all := lines(t, buf)
	require.Len(t, all, 1)
	want(t, all[0], "job.items_done", "2")
}
