package secrets

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/systemd"
)

const (
	fieldRef = "op://Example/Service/password"
	fileRef  = "op://Example/Service/archive.bin"
)

type benchmarkProvider struct {
	version          byte
	batches, lookups int
}

func (p *benchmarkProvider) ResolveSecrets(_ context.Context, refs []string) (map[string]string, error) {
	p.batches++
	p.lookups += len(refs)
	return map[string]string{fieldRef: fmt.Sprintf("fixture-%d", p.version)}, nil
}

func (p *benchmarkProvider) ResolveFiles(_ context.Context, refs []string) (map[string][]byte, error) {
	p.batches++
	p.lookups += len(refs)
	data := make([]byte, 4096)
	data[0], data[1] = p.version, 0xff
	return map[string][]byte{fileRef: data}, nil
}

func benchmarkConfig(n int, dir string) *config.Config {
	cfg := &config.Config{SystemdIntegration: config.SystemdIntegration{
		Enable: true, RestartOnChange: true,
		ChangeDetection: config.ChangeDetection{Enable: true, HashFile: filepath.Join(dir, "state.json")},
	}}
	services := []string{"fixture"}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("output%04d", i)
		switch i % 5 {
		case 4:
			marker := config.Placeholder(fmt.Sprintf("output%04d", i-1))
			cfg.Templates = append(cfg.Templates, config.Template{Name: name, Path: name, Content: "key=" + marker, Services: services})
		case 2:
			cfg.Secrets = append(cfg.Secrets, config.Secret{Name: name, Path: name, Reference: fileRef, Kind: config.SecretKindFile, Services: services})
		default:
			cfg.Secrets = append(cfg.Secrets, config.Secret{Name: name, Path: name, Reference: fieldRef, Services: services})
		}
	}
	return cfg
}

func BenchmarkRefresh(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		for _, mode := range []string{"rotate", "unchanged"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				benchmarkRefresh(b, n, mode == "rotate")
			})
		}
	}
}

func benchmarkRefresh(b *testing.B, n int, rotate bool) {
	dir := b.TempDir()
	b.Setenv("PATH", dir)
	log := filepath.Join(dir, "calls")
	b.Setenv("BENCH_CALLS", log)
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(`#!/bin/sh
set -eu
case "$1" in
  show) printf p >> "$BENCH_CALLS"; echo ActiveState=active ;;
  --no-block) printf a >> "$BENCH_CALLS" ;;
  *) exit 1 ;;
esac
`), 0700); err != nil {
		b.Fatal(err)
	}
	cfg := benchmarkConfig(n, dir)
	provider := &benchmarkProvider{}
	processor := NewProcessor(provider, filepath.Join(dir, "outputs"))
	refresh := func() {
		result, err := processor.Process(cfg)
		if err != nil {
			b.Fatal(err)
		}
		manager, err := systemd.NewManager(cfg.SystemdIntegration)
		if err != nil {
			b.Fatal(err)
		}
		outputs := systemd.SecretOutputs(cfg.Secrets, result.SecretPaths)
		for _, tmpl := range result.Templates {
			outputs = append(outputs, systemd.Output{Name: tmpl.Name, Path: tmpl.Path, Services: tmpl.Services})
		}
		if err := manager.ProcessOutputChanges(outputs); err != nil {
			b.Fatal(err)
		}
	}
	// Seed all outputs and durable checkpoints outside the timed region.
	refresh()
	previous := make([]os.FileInfo, n)
	snapshot := func() int {
		writes := 0
		for i, old := range previous {
			info, err := os.Stat(filepath.Join(dir, "outputs", fmt.Sprintf("output%04d", i)))
			if err != nil {
				b.Fatal(err)
			}
			if old != nil && !os.SameFile(old, info) {
				writes++
			}
			previous[i] = info
		}
		return writes
	}
	snapshot()
	wantCalls, wantWrites := "p", 0
	if rotate {
		wantCalls, wantWrites = "pa", n
	}
	reset := func() {
		provider.batches, provider.lookups = 0, 0
		if err := os.Truncate(log, 0); err != nil {
			b.Fatal(err)
		}
	}
	reset()
	var totalWrites, processes, batches, lookups int
	b.ReportAllocs()
	for b.Loop() {
		if rotate {
			provider.version ^= 1
		}
		refresh()
		b.StopTimer()
		calls, err := os.ReadFile(log)
		writes := snapshot()
		if err != nil || string(calls) != wantCalls || writes != wantWrites || provider.batches != 2 || provider.lookups != 2 {
			b.Fatalf("calls=%q (%v), writes=%d, batches=%d, lookups=%d", calls, err, writes, provider.batches, provider.lookups)
		}
		totalWrites += writes
		processes += len(calls)
		batches += provider.batches
		lookups += provider.lookups
		reset()
		b.StartTimer()
	}
	b.ReportMetric(float64(totalWrites)/float64(b.N), "outputs-written/op")
	b.ReportMetric(float64(processes)/float64(b.N), "processes/op")
	b.ReportMetric(float64(lookups)/float64(b.N), "lookups/op")
	b.ReportMetric(float64(batches)/float64(b.N), "batches/op")
}
