package ota

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type sizedBodyClient struct{ size int }

func (c sizedBodyClient) Do(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: int64(c.size),
		Body:          io.NopCloser(bytes.NewReader(make([]byte, c.size))),
	}, nil
}

func TestDownloadFileReportsProgressOncePerPercent(t *testing.T) {
	tests := []struct {
		name          string
		component     string
		startProgress float32
	}{
		{"app", "app", 0},
		{"system", "system", 0},
		{"app retry after a finished download", "app", 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var progress []float32
			logger := zerolog.Nop()
			s := NewState(Options{
				SkipConfirmSystem: true,
				Logger:            &logger,
				GetHTTPClient:     func() HttpClient { return sizedBodyClient{size: 33 << 20} },
				OnStateUpdate: func(state *RPCState) {
					p := state.AppDownloadProgress
					if tt.component == "system" {
						p = state.SystemDownloadProgress
					}
					require.NotNil(t, p)
					progress = append(progress, *p)
				},
			})
			status := s.componentUpdateStatuses[tt.component]
			status.downloadProgress = tt.startProgress
			s.componentUpdateStatuses[tt.component] = status

			err := s.downloadFile(context.Background(), filepath.Join(t.TempDir(), "update"), "https://example.invalid/update", tt.component)
			if err != nil {
				require.ErrorContains(t, err, "error syncing filesystem")
			}

			require.Equal(t, 100, len(progress), "state updates for one download")
			require.Equal(t, float32(1), progress[len(progress)-1])
			for i := 1; i < len(progress); i++ {
				require.Greater(t, progress[i], progress[i-1])
			}
		})
	}
}
