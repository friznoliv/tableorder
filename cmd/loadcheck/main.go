package main

import (
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

type result struct {
	elapsed time.Duration
	err     error
}

func main() {
	url := flag.String("url", "http://127.0.0.1:8080/v1/menu/dishes", "catalog endpoint")
	count := flag.Int("requests", 120, "number of requests")
	parallel := flag.Int("parallel", 12, "simultaneous clients")
	budget := flag.Duration("p95", 200*time.Millisecond, "maximum p95 latency")
	flag.Parse()
	if *count < 1 || *parallel < 1 || *parallel > *count {
		fmt.Fprintln(os.Stderr, "expected 1 <= parallel <= requests")
		os.Exit(2)
	}

	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: *parallel}}
	jobs := make(chan struct{}, *count)
	results := make(chan result, *count)
	for i := 0; i < *count; i++ {
		jobs <- struct{}{}
	}
	close(jobs)
	var workers sync.WaitGroup
	for i := 0; i < *parallel; i++ {
		workers.Go(func() {
			for range jobs {
				started := time.Now()
				err := fetch(client, *url)
				results <- result{time.Since(started), err}
			}
		})
	}
	workers.Wait()
	close(results)
	durations := make([]time.Duration, 0, *count)
	failures := 0
	for result := range results {
		if result.err != nil {
			if failures == 0 {
				fmt.Fprintln(os.Stderr, result.err)
			}
			failures++
		}
		durations = append(durations, result.elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	percentile := func(fraction float64) time.Duration {
		return durations[int(math.Ceil(float64(len(durations))*fraction))-1].Round(time.Microsecond)
	}
	p95 := percentile(.95)
	fmt.Printf("requests=%d concurrency=%d errors=%d p50=%s p95=%s p99=%s\n",
		*count, *parallel, failures, percentile(.5), p95, percentile(.99))
	if failures != 0 || p95 > *budget {
		os.Exit(1)
	}
}

func fetch(client *http.Client, target string) error {
	response, err := client.Get(target)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP response %d", response.StatusCode)
	}
	return nil
}
