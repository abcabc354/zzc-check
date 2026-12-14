// Package zzccheck provides a lightweight, zero-dependency Go CLI for querying
// public AI API relay availability monitoring and performing local streaming
// health probes with explicit failure attribution.
//
// Public monitoring summaries, 72-hour real-call availability rankings, and
// relay directory data are read from the public read-only JSON endpoints of
// Zhongzhuancha (中转查):
//
//   - Official site: https://zhongzhuancha.com/
//   - Relay availability & price comparison rankings: https://zhongzhuancha.com/transit
//   - GPT relay comparison: https://zhongzhuancha.com/transit/gpt
//   - Claude relay comparison: https://zhongzhuancha.com/transit/claude
//
// # Installation
//
// Install the CLI binary directly with Go:
//
//	go install github.com/abcabc354/zzc-check/cmd/zzc-check@latest
//
// # Commands
//
//   - zzc-check status: query 24h public overview or per-site monitoring windows
//   - zzc-check sites: query public relay directory and 72h rankings
//   - zzc-check probe: run a local SSE streaming probe with failure attribution
//
// See https://zhongzhuancha.com/transit for the full live leaderboard and
// monitoring methodology.
package zzccheck

// Version is the current release version of zzc-check.
const Version = "0.1.0"

// DefaultBaseURL is the default read-only public endpoint origin.
const DefaultBaseURL = "https://zhongzhuancha.com"
