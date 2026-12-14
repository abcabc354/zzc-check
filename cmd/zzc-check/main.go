package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/abcabc354/zzc-check/internal/probe"
	"github.com/abcabc354/zzc-check/internal/zzc"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "status":
		os.Exit(runStatus(os.Args[2:]))
	case "sites":
		os.Exit(runSites(os.Args[2:]))
	case "probe":
		os.Exit(runProbe(os.Args[2:]))
	case "version", "-v", "--version":
		fmt.Printf("zzc-check %s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println(`zzc-check — 中转查公开监测查询与轻量标准测活 CLI（单二进制、零敏感配置）

用法:
  zzc-check status [flags]   查询 zhongzhuancha.com 公开 24h 汇总或指定窗口可用率
  zzc-check sites  [flags]   查询 zhongzhuancha.com 公开目录与 72h 榜单
  zzc-check probe  [flags]   使用本地环境变量 API Key 对指定中转接口执行标准流式测活与失败归因
  zzc-check version          显示版本信息

更多文档: https://zhongzhuancha.com/ | https://zhongzhuancha.com/transit`)
}

func runStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	baseURL := fs.String("base-url", zzc.DefaultBaseURL, "zhongzhuancha base URL")
	hours := fs.Int("hours", 72, "monitoring window in hours (24, 72, 168, 720)")
	site := fs.String("site", "", "optional site slug or name filter")
	asJSON := fs.Bool("json", false, "output JSON")
	timeout := fs.Duration("timeout", 12*time.Second, "HTTP timeout")
	_ = fs.Parse(args)

	client, err := zzc.NewClient(*baseURL, *timeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	ctx := context.Background()
	if strings.TrimSpace(*site) != "" {
		mon, err := client.GetMonitoring(ctx, *hours, *site, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if *asJSON {
			writeJSON(mon)
			return 0
		}
		fmt.Printf("中转查真实调用监测（窗口 %dh，生成时间 %s）\n", mon.Hours, mon.GeneratedAt)
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SITE\tMODEL\tPROTOCOL\tPASSED/TOTAL\tAVAILABILITY")
		for _, ch := range mon.Items {
			avail := "null"
			if ch.Availability != nil {
				avail = fmt.Sprintf("%.2f%%", *ch.Availability*100)
			}
			samples := "null"
			if ch.Passed != nil && ch.Total != nil {
				samples = fmt.Sprintf("%d/%d", *ch.Passed, *ch.Total)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", ch.SiteSlug, ch.Model, ch.Protocol, samples, avail)
		}
		_ = tw.Flush()
		fmt.Printf("\n核对地址: %s/transit\n", client.BaseURL)
		return 0
	}

	sum, err := client.GetSummary(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		writeJSON(sum)
		return 0
	}
	if sum.Summary == nil {
		fmt.Println("当前未返回 24h 汇总数据。")
		return 1
	}
	s := sum.Summary
	fmt.Printf("中转查近 24 小时真实模型调用总览（来源: %s/transit）\n", client.BaseURL)
	fmt.Printf("覆盖站点: %d 家 | 活跃通道: %d 组 | 总样本: %d | 通过: %d (%.2f%%)\n",
		s.Sites, s.Channels, s.Total, s.Passed, s.Availability*100)
	fmt.Printf("正常: %d | 慢响应: %d | 失败: %d\n\n", s.Normal, s.Slow, s.Failed)
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VENDOR\tPASSED/TOTAL\tAVAILABILITY")
	for _, v := range s.Vendors {
		fmt.Fprintf(tw, "%s\t%d/%d\t%.2f%%\n", v.Vendor, v.Passed, v.Total, v.Availability*100)
	}
	_ = tw.Flush()
	return 0
}

func runSites(args []string) int {
	fs := flag.NewFlagSet("sites", flag.ExitOnError)
	baseURL := fs.String("base-url", zzc.DefaultBaseURL, "zhongzhuancha base URL")
	q := fs.String("q", "", "keyword filter")
	model := fs.String("model", "", "model family (GPT, Claude, Gemini, DeepSeek, Grok)")
	sortBy := fs.String("sort", "availability", "sort by: score, availability, price")
	invoice := fs.Bool("invoice", false, "only sites with public invoice support")
	limit := fs.Int("limit", 10, "max rows (1-24)")
	asJSON := fs.Bool("json", false, "output JSON")
	timeout := fs.Duration("timeout", 12*time.Second, "HTTP timeout")
	_ = fs.Parse(args)

	client, err := zzc.NewClient(*baseURL, *timeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	res, err := client.ListSites(context.Background(), zzc.SitesQuery{
		Query:       *q,
		Model:       *model,
		InvoiceOnly: *invoice,
		Sort:        *sortBy,
		Limit:       *limit,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		writeJSON(res)
		return 0
	}

	fmt.Printf("中转查公开目录（目录总数 %d，命中 %d，快照 %s）\n", res.DirectoryTotal, res.Total, res.GeneratedAt)
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SLUG\tDOMAIN\t72H AVAIL\tSAMPLES\tAVG LATENCY\tINVOICE\tREFUND")
	for _, s := range res.Items {
		avail := "未采样"
		if s.Availability != nil {
			avail = fmt.Sprintf("%.2f%%", *s.Availability*100)
		}
		lat := "-"
		if s.Latency != nil {
			lat = fmt.Sprintf("%.0fms", *s.Latency)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d/%d\t%s\t%s\t%s\n",
			s.Slug, s.Domain, avail, s.CompletionPassed, s.CompletionSamples, lat,
			formatTriBool(s.SupportsInvoice), formatTriBool(s.SupportsRefund))
	}
	_ = tw.Flush()
	fmt.Printf("\n注: 未采样/未知均不等于 0 或不支持。核对地址: %s/transit\n", client.BaseURL)
	return 0
}

func runProbe(args []string) int {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	endpoint := fs.String("endpoint", "", "target HTTPS relay base URL (e.g. https://relay.example/v1)")
	protocol := fs.String("protocol", "openai", "protocol: openai or anthropic")
	model := fs.String("model", "", "model identifier to probe")
	apiKeyEnv := fs.String("api-key-env", "ZZC_API_KEY", "environment variable holding API key (never pass key in config files)")
	stream := fs.Bool("stream", true, "enable SSE streaming probe")
	timeout := fs.Duration("timeout", 30*time.Second, "probe timeout")
	allowPrivate := fs.Bool("allow-private", false, "allow HTTP or localhost/private IP targets (local testing only)")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	apiKey := strings.TrimSpace(os.Getenv(*apiKeyEnv))
	res := probe.Run(context.Background(), probe.Options{
		Endpoint:     *endpoint,
		Protocol:     *protocol,
		Model:        *model,
		APIKey:       apiKey,
		Stream:       *stream,
		Timeout:      *timeout,
		AllowPrivate: *allowPrivate,
	})

	if *asJSON {
		writeJSON(res)
	} else {
		ttft := "-"
		if res.TTFTMs != nil {
			ttft = fmt.Sprintf("%dms", *res.TTFTMs)
		}
		fmt.Printf("Endpoint:      %s\n", res.Endpoint)
		fmt.Printf("Protocol:      %s (stream=%v)\n", res.Protocol, res.Stream)
		fmt.Printf("Model:         %s (returned=%s)\n", res.Model, res.ReturnedModel)
		fmt.Printf("HTTP Status:   %d\n", res.HTTPStatus)
		fmt.Printf("Verdict:       ok=%v | attribution=%s\n", res.OK, res.Attribution)
		fmt.Printf("Detail:        %s\n", res.Detail)
		fmt.Printf("Latency:       ttft=%s | total=%dms\n", ttft, res.DurationMs)
	}

	if !res.OK {
		return 1
	}
	return 0
}

func formatTriBool(v *bool) string {
	if v == nil {
		return "未知"
	}
	if *v {
		return "支持"
	}
	return "不支持"
}

func writeJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
