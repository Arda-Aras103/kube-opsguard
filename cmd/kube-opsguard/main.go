package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Arda-Aras103/kube-opsguard/internal/logparse"
	"github.com/Arda-Aras103/kube-opsguard/internal/metrics"
	"github.com/Arda-Aras103/kube-opsguard/internal/policy"
	"github.com/Arda-Aras103/kube-opsguard/internal/reconciler"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func main() {
	kubeconfig := flag.String("kubeconfig", "", "path to kubeconfig (defaults to in-cluster, then ~/.kube/config)")
	logFile := flag.String("log-file", "", "path to Loghub-style Kubernetes log file for offline analysis (use - for stdin)")
	dryRun := flag.Bool("dry-run", true, "report actions without mutating resources")
	interval := flag.Duration("interval", 30*time.Second, "reconcile interval")
	metricsAddr := flag.String("metrics-addr", ":9090", "health and metrics listen address")
	businessHours := flag.String("business-hours", "", "optional weekday shield window, e.g. 09:00-18:00@Europe/Istanbul")
	once := flag.Bool("once", false, "reconcile once and exit")
	jsonOutput := flag.Bool("json", false, "print reports as JSON")
	flag.Parse()

	if *logFile != "" {
		report, err := runLogFile(*logFile)
		if err != nil {
			log.Fatal(err)
		}
		printReport(report, *jsonOutput)
		return
	}

	if err := validateBusinessHours(*businessHours); err != nil {
		log.Fatalf("invalid --business-hours: %v", err)
	}

	cfg, err := config(*kubeconfig)
	if err != nil {
		log.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	counters := &metrics.Counters{}
	server := &http.Server{Addr: *metricsAddr, Handler: metrics.Handler(counters), ReadHeaderTimeout: 5 * time.Second}
	if *metricsAddr != "" {
		go func() {
			if e := server.ListenAndServe(); e != nil && e != http.ErrServerClosed {
				log.Printf("metrics server: %v", e)
			}
		}()
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(c)
	}()
	r := &reconciler.Reconciler{
		Client:               client,
		DryRun:               *dryRun,
		DefaultBusinessHours: *businessHours,
	}
	run := func() {
		report, e := r.Reconcile(ctx)
		counters.Runs.Add(1)
		if e != nil {
			log.Printf("reconcile failed: %v", e)
			return
		}
		counters.Findings.Add(uint64(len(report.Findings)))
		counters.Actions.Add(uint64(len(report.Actions)))
		counters.DeferredBusinessHours.Add(uint64(len(report.DeferredBusinessHours)))
		counters.DeferredActiveTraffic.Add(uint64(len(report.DeferredActiveTraffic)))
		printReport(report, *jsonOutput)
	}
	if *once {
		run()
		return
	}
	if *interval <= 0 {
		log.Fatal("interval must be positive")
	}
	run()
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func validateBusinessHours(spec string) error {
	if spec == "" {
		return nil
	}
	_, err := policy.InBusinessHours(spec, time.Now().UTC())
	return err
}

func runLogFile(path string) (reconciler.Report, error) {
	var r io.Reader
	if path == "-" {
		r = os.Stdin
	} else {
		f, err := os.Open(path)
		if err != nil {
			return reconciler.Report{}, fmt.Errorf("open log file: %w", err)
		}
		defer f.Close()
		r = f
	}
	findings, err := logparse.ParseK8sLogStream(r)
	if err != nil {
		return reconciler.Report{}, err
	}
	return reconciler.Report{
		Timestamp: time.Now().UTC(),
		Findings:  findings,
	}, nil
}

func printReport(report reconciler.Report, jsonOutput bool) {
	if jsonOutput {
		_ = json.NewEncoder(os.Stdout).Encode(report)
		return
	}
	fmt.Printf("%s: %d findings, %d actions, %d protected skips, %d business-hours deferred, %d active-traffic deferred\n",
		report.Timestamp.Format(time.RFC3339), len(report.Findings), len(report.Actions),
		len(report.SkippedProtected), len(report.DeferredBusinessHours), len(report.DeferredActiveTraffic))
	for _, f := range report.Findings {
		ref := f.Kind + "/" + f.Name
		if f.Namespace != "" {
			ref = f.Kind + "/" + f.Namespace + "/" + f.Name
		}
		fmt.Printf("- [%s] %s: %s\n", f.Code, ref, f.Message)
		if f.Evidence != "" {
			fmt.Printf("    evidence: %s\n", f.Evidence)
		}
		for _, step := range f.NextSteps {
			fmt.Printf("    next: %s\n", step)
		}
	}
}

func config(path string) (*rest.Config, error) {
	if path != "" {
		return clientcmd.BuildConfigFromFlags("", path)
	}
	if c, e := rest.InClusterConfig(); e == nil {
		return c, nil
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	return clientcmd.BuildConfigFromFlags("", filepath.Join(home, ".kube", "config"))
}
