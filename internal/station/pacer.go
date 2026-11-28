package station

import (
	"context"
	"time"
)

// pacer holds each page back until the audio it ends with is due. Blocking
// the writer throttles the whole encode to the pace listeners play at.
// Once ctx is done it stops waiting, so the end of the stream still goes out.
type pacer struct {
	ctx   context.Context
	next  func(page) error
	start time.Time
}

func (p *pacer) send(pg page) error {
	if p.start.IsZero() {
		p.start = time.Now()
	}
	if pg.granule > 0 {
		due := p.start.Add(time.Duration(float64(pg.granule) / float64(pg.rate) * float64(time.Second)))
		t := time.NewTimer(time.Until(due))
		select {
		case <-p.ctx.Done():
		case <-t.C:
		}
		t.Stop()
	}
	return p.next(pg)
}
