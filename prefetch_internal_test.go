package html2pdf

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var volatilePDF = regexp.MustCompile(`/CreationDate \([^)]*\)|/ID \[[^\]]*\]`)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchDeduplicatesConcurrentLoads(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		<-release
		_, _ = w.Write([]byte("data"))
	}))
	defer srv.Close()
	l, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, nil)
	require.NoError(t, err)
	var wg sync.WaitGroup
	results := make([]*resource, 16)
	for i := range results {
		wg.Go(func() {
			results[i] = l.fetch(srv.URL+"/x#frag"+fmt.Sprint(i%3), false)
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	assert.Equal(t, int32(1), calls.Load(), "requests")
	for _, r := range results {
		require.Same(t, results[0], r, "want the shared result")
		require.NoError(t, r.err)
		require.Equal(t, "data", string(r.data))
	}
}
