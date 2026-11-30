package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/webui"
)

func main() {
	ui := flag.String("ui", "t", "ui mode: t | web")
	ver := flag.Bool("version", false, "print version")
	forceInetlookupUpd := flag.Bool("force-inetlookup-update", false, "force run the inetlookup update mechanism")
	forceUpd := flag.Bool("force-update", false, "force run the dpi-ch update mechanism")
	all := flag.Bool("all", false, "run all checks immediately (result to file)")
	var importAll, cfgPath string
	nonEmptyFlag("import-all", "report", "view an ALL report from a JSON/YAML `file`", &importAll)
	nonEmptyFlag("cfg", "config", "path to a YAML config `file` (default: platform config.yaml)", &cfgPath)
	flag.Parse()

	if *ui != "t" && *ui != "web" {
		log.Fatalf("unknown --ui value: %s", *ui)
	}

	var tuiOpt tui.TuiOpt
	if importAll != "" {
		if *all || *forceUpd || *forceInetlookupUpd || *ui != "t" {
			log.Fatal("--import-all requires --ui=t and cannot be combined with --all or forced updates")
		}
		file, err := filepath.Abs(importAll)
		if err != nil {
			log.Fatalf("import path: %v", err)
		}
		report, err := fullcheck.Import(file)
		if err != nil {
			log.Fatalf("import report: %v", err)
		}
		tuiOpt = tui.TuiOpt{Report: report, ReportPath: file}
	} else if *ui == "web" && (*all || *forceUpd) {
		log.Fatal("--all and --force-update require --ui=t")
	}

	if !*ver || cfgPath != "" {
		if err := config.Load(cfgPath, *all, *forceUpd, *forceInetlookupUpd); err != nil {
			log.Fatalf("config load err: %v", err)
		}
	}
	if *ver {
		fmt.Println(version.Value)
		return
	}

	if config.Get().Debug {
		dataDir := config.Get().DataDir
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			log.Fatalf("debug log err: %v", err)
		}
		f, err := os.OpenFile(filepath.Join(dataDir, "debug.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			log.Fatalf("debug log err: %v", err)
		}
		defer f.Close()
		log.SetOutput(f)
		log.SetPrefix("debug ")
	} else {
		log.SetOutput(io.Discard)
	}

	lookupCtx, stopLookup := context.WithCancel(context.Background())
	defer stopLookup()
	var forced <-chan error
	var lookupDone <-chan struct{}
	if importAll == "" {
		forced, lookupDone = inetlookup.Init(lookupCtx)
	}

	var runErr error
	switch *ui {
	case "t":
		tuiOpt.ForcedLookupResult = forced
		runErr = tui.Tui(tuiOpt)
	case "web":
		runErr = webui.Webui(forced)
	}

	stopLookup()
	if lookupDone != nil {
		<-lookupDone
	}

	if err := inetutil.CloseKeyLogs(); err != nil {
		log.Printf("close TLS key logs: %v", err)
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
		os.Exit(1)
	}
}

func nonEmptyFlag(name, kind, usage string, dst *string) {
	flag.Func(name, usage, func(val string) error {
		if val == "" {
			return fmt.Errorf("%s path must not be empty", kind)
		}
		*dst = val
		return nil
	})
}
