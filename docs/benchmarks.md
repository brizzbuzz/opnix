# Local refresh benchmark

`BenchmarkRefresh` measures processing and service notification, not CLI startup,
JSON decoding, network latency or time spent inside real services. Run from the
repository root with Go and a POSIX shell. No account, root or systemd is needed.

```sh
go test ./internal/secrets -run '^$' -bench '^BenchmarkRefresh$' \
  -benchmem -benchtime=3x -count=3 -cpu=1
```

Each group of five outputs contains three named fields sharing one reference,
one 4 KiB binary file sharing a second reference, and one rendered template.
All outputs declare the same consumer. The benchmark seeds a temporary tree and
change state before timing. Each iteration validates, resolves, renders, publishes,
loads the checkpoint in a new manager, hashes files and runs a fake systemctl.
Rotation alternates equal-length payloads. Unchanged runs reuse identical bytes.

Outside the timer, the benchmark checks output file identities, the fake command
log and provider counters on **every** iteration. These counts were identical
before and after at all three sizes:

| Case | Output replacements | Provider lookups | Provider batches | Subprocesses |
| --- | ---: | ---: | ---: | --- |
| Rotate N outputs | N | 2 | 2 | 1 probe + 1 action |
| Unchanged | 0 | 2 | 2 | 1 probe |

Replacements count changed file identities, not write syscalls or state-file
updates. Lookups count references passed to the fake provider, not SDK requests.

## Measurements for #95

Apple M5, darwin/arm64, Go 1.27.5. Each cell shows the median before → after
across three runs of three iterations. MB is decimal allocated bytes per operation,
not peak memory. Filesystem, path lengths, symlinks and process startup affect
results, especially short runs. These are observations, not CI thresholds.

| Case | Outputs | ms/op | MB/op | Allocations/op |
| --- | ---: | ---: | ---: | ---: |
| Rotate | 10 | 8.81 → 8.42 | 0.74 → 0.52 | 4,751 → 1,372 |
| Unchanged | 10 | 6.04 → 3.23 | 0.70 → 0.48 | 4,517 → 1,139 |
| Rotate | 100 | 34.20 → 26.51 | 11.64 → 4.70 | 86,409 → 10,749 |
| Unchanged | 100 | 13.91 → 6.49 | 11.15 → 4.26 | 84,521 → 8,866 |
| Rotate | 1,000 | 406.69 → 211.87 | 576.37 → 47.51 | 4,896,060 → 105,731 |
| Unchanged | 1,000 | 237.48 → 40.88 | 571.08 → 42.19 | 4,877,949 → 87,623 |

In the 1,000-output unchanged profile, pairwise path comparisons accounted for
about 83% of allocated bytes. Indexing output paths and their ancestors brought
the median to 135 ms in an intermediate run. Resolving the eleven protected
prefixes once per preflight instead of per candidate brought it to 75 ms.
At that point placeholder generation accounted for about 81% of allocated
objects. Computing field and file markers once per refresh removed the repeated
work. No path index, marker table or plaintext cache persists across refreshes.

To reproduce the baseline with the same benchmark, run the following from the
#95 revision in Bash. The Go overlay reads the four original production files
from commit `29bab18` without changing the checkout.

```bash
tmp=$(mktemp -d)
files=(internal/config/{config,templates}.go internal/secrets/{processor,templates}.go)
for file in "${files[@]}"; do
  mkdir -p "$tmp/$(dirname "$file")"
  git show "29bab18:$file" > "$tmp/$file"
done
jq -n --arg dir "$tmp" '{Replace: ($ARGS.positional | map({key: ., value: ($dir + "/" + .)}) | from_entries)}' \
  --args "${files[@]}" > "$tmp/before.json"
go test -overlay="$tmp/before.json" ./internal/secrets -run '^$' \
  -bench '^BenchmarkRefresh$' -benchmem -benchtime=3x -count=3 -cpu=1
```
