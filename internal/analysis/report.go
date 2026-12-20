package analysis

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"math"
	"strings"

	"github.com/singprobe/singprobe/internal/model"
)

//go:embed report.html
var reportSource string

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"instant":   instant,
	"endpoint":  endpoint,
	"direction": direction,
	"metric": func(v *float64) string {
		if v == nil {
			return "—"
		}
		return fmt.Sprintf("%.2f", *v)
	},
	"percent": func(v *float64) string {
		if v == nil {
			return "—"
		}
		if *v > 99.995 && *v < 100 {
			return ">99.99%"
		}
		if *v > 0 && *v < 0.005 {
			return "<0.01%"
		}
		return fmt.Sprintf("%.2f%%", *v)
	},
	"chart":   plot,
	"version": func() string { return model.Version },
}).Parse(reportSource))

func exportReport(w io.Writer, a Analysis) error { return reportTemplate.Execute(w, a) }

type trend struct {
	Label, Unit string
	Path        string
	High, Low   float64
}

// plot generates only numeric SVG coordinates. No page scripts, remote
// fonts, or untrusted strings are needed to draw the offline trend chart.
func plot(a Analysis, points []Point) trend {
	get := func(p Point) *float64 { return p.LatencyMS }
	result := trend{Label: "平均延迟", Unit: "ms", Low: math.Inf(1), High: math.Inf(-1)}
	if a.Target.Kind == "throughput" {
		result.Label, result.Unit = "平均下载吞吐量", "Mbps"
		get = func(p Point) *float64 { return p.AvgMbps }
	}
	for _, p := range points {
		if v := get(p); v != nil {
			result.Low = min(result.Low, *v)
			result.High = max(result.High, *v)
		}
	}
	if result.High < result.Low || a.To <= a.From {
		return result
	}
	var path strings.Builder
	continuous := false
	for i, p := range points {
		v := get(p)
		if v == nil {
			continuous = false
			continue
		}
		end := a.To
		if i+1 < len(points) {
			end = points[i+1].At
		}
		x := 960 * (float64(p.At-a.From) + float64(end-p.At)/2) / float64(a.To-a.From)
		y := 70.0
		if result.High != result.Low {
			y = 132 - 124*(*v-result.Low)/(result.High-result.Low)
		}
		if !continuous {
			// A round zero-length stroke makes an isolated sample visible.
			fmt.Fprintf(&path, "M%.2f %.2fh0", x, y)
		} else {
			fmt.Fprintf(&path, "L%.2f %.2f", x, y)
		}
		continuous = true
	}
	result.Path = path.String()
	return result
}
