//go:build live

package providers

import (
	"context"
	"testing"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

func TestLiveAllProviders(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)

	for _, p := range All() {
		p := p
		spec := p.Spec()
		t.Run(spec.Name, func(t *testing.T) {
			t.Parallel()
			client, err := epg.NewHTTPClient(epg.ClientOptions{
				Referer:      spec.Referer,
				TPS:          spec.TPS,
				ExtraHeaders: spec.ExtraHeaders,
				Logf:         func(f string, args ...any) { t.Logf(f, args...) },
			})
			if err != nil {
				t.Fatalf("NewHTTPClient: %v", err)
			}

			chs, err := p.FetchChannels(ctx, client, func(f string, args ...any) { t.Logf(f, args...) })
			if err != nil {
				t.Fatalf("FetchChannels failed: %v", err)
			}
			if len(chs) == 0 {
				t.Fatalf("FetchChannels returned 0 channels")
			}
			t.Logf("%s: fetched %d channels (sample: %s / %s)", spec.Name, len(chs), chs[0].Name, chs[0].ServiceID)

			// Pick first 2 channels to test FetchPrograms.
			n := 2
			if len(chs) < n {
				n = len(chs)
			}
			reqChs := make([]*epg.Channel, 0, n)
			for i := 0; i < n; i++ {
				reqChs = append(reqChs, &epg.Channel{
					ID:        chs[i].ServiceID + "." + spec.Name,
					Provider:  spec.Name,
					ServiceID: chs[i].ServiceID,
					Name:      chs[i].Name,
					No:        chs[i].No,
					Category:  chs[i].Category,
				})
			}

			if err := p.FetchPrograms(ctx, client, reqChs, 1, func(f string, args ...any) { t.Logf(f, args...) }); err != nil {
				t.Fatalf("FetchPrograms failed: %v", err)
			}

			totalProgs := 0
			for _, ch := range reqChs {
				totalProgs += len(ch.Programs)
				t.Logf("%s channel %s: %d programs", spec.Name, ch.Name, len(ch.Programs))
				if len(ch.Programs) > 0 {
					sample := ch.Programs[0]
					t.Logf("  sample: [%s ~ %s] %s", sample.StartTime.Format("15:04"), sample.EndTime.Format("15:04"), sample.Title)
				}
			}
			if totalProgs == 0 {
				t.Errorf("%s: FetchPrograms returned 0 programs across %d sample channels", spec.Name, n)
			}
		})
	}
}
