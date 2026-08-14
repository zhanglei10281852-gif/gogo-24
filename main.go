package main

import (
	"flag"
	"fmt"
	"os"

	"cbamcalc/internal/config"
	"cbamcalc/internal/declaration"
	"cbamcalc/internal/engine"
	"cbamcalc/internal/report"
)

func main() {
	configPath := flag.String("config", "", "配置文件路径 (JSON) [必填]")
	declPath := flag.String("declarations", "", "进口申报清单路径 (CSV 或 JSON) [必填]")
	format := flag.String("format", "text", "输出格式: text 或 json")
	strict := flag.Bool("strict", false, "严格模式：关键数据缺失时以非零退出码退出")
	output := flag.String("output", "", "输出文件路径 (默认输出到标准输出)")

	flag.StringVar(configPath, "c", "", "配置文件路径 (JSON) [必填] (短格式)")
	flag.StringVar(declPath, "d", "", "进口申报清单路径 (CSV 或 JSON) [必填] (短格式)")
	flag.StringVar(output, "o", "", "输出文件路径 (短格式)")
	flag.BoolVar(strict, "s", false, "严格模式 (短格式)")

	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "CBAMcalc - 欧盟碳边境调节机制(CBAM)合规碳关税离线计算器")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "用法: cbamcalc --config <config.json> --declarations <declarations.(csv|json)> [选项]")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "选项:")
		flag.PrintDefaults()
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "示例:")
		fmt.Fprintln(os.Stderr, "  cbamcalc -c examples/config.json -d examples/declarations.csv")
		fmt.Fprintln(os.Stderr, "  cbamcalc -c cfg.json -d decl.json --format json --strict -o result.json")
	}

	flag.Parse()

	if *configPath == "" || *declPath == "" {
		flag.Usage()
		os.Exit(2)
	}

	fmtFlag := report.FormatText
	switch *format {
	case "json", "JSON":
		fmtFlag = report.FormatJSON
	case "text", "TEXT", "":
		fmtFlag = report.FormatText
	default:
		fmt.Fprintf(os.Stderr, "错误: 不支持的格式 %q, 请使用 text 或 json\n", *format)
		os.Exit(2)
	}

	cfg, err := config.LoadFromFile(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "配置文件加载失败: %v\n", err)
		os.Exit(1)
	}

	pr, err := declaration.LoadFromFile(*declPath, *strict)
	if err != nil {
		fmt.Fprintf(os.Stderr, "申报清单加载失败: %v\n", err)
		os.Exit(1)
	}

	eng := engine.NewEngine(cfg, *strict)
	result, err := eng.Calculate(pr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "计算错误: %v\n", err)
		if *strict {
			os.Exit(1)
		}
	}

	out := os.Stdout
	if *output != "" {
		f, err := os.Create(*output)
		if err != nil {
			fmt.Fprintf(os.Stderr, "创建输出文件失败: %v\n", err)
			os.Exit(1)
		}
		defer f.Close()
		out = f
	}

	if err := report.Render(out, result, cfg, fmtFlag); err != nil {
		fmt.Fprintf(os.Stderr, "渲染报告失败: %v\n", err)
		os.Exit(1)
	}

	if *strict && (len(result.Errors) > 0 || result.HasFatalError) {
		os.Exit(1)
	}
}
