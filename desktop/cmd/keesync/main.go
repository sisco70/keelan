package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"keesync/desktop/internal/client"
	"keesync/desktop/internal/config"
	"keesync/desktop/internal/syncer"
)

// version is injected at build time via -ldflags "-X main.version=...".
var version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "pair":
		cmdPair(os.Args[2:])
	case "sync":
		cmdSync()
	case "status":
		cmdStatus()
	case "resolve":
		cmdResolve()
	case "daemon":
		cmdDaemon(os.Args[2:])
	case "about":
		cmdAbout()
	case "version", "-v", "--version":
		fmt.Println("keesync", version)
	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`keesync - Fast local-network KeePass (.kdbx) sync daemon & CLI

Usage:
  keesync pair [keesync://...] [--db <id>] [--file <path.kdbx>] [--device <name>]
  keesync pair --host <host[:port]> --pin <XXXX-XXXX> --db <id> --file <path.kdbx>
                               Pair with a keesync-server via URI or short PIN (default port 8443)
  keesync sync                 Sync all configured databases now
  keesync status               Show local and server status for all databases
  keesync resolve              Merge pending conflicts via keepassxc-cli
  keesync daemon [--interval 15s]  Run silent background sync daemon (watches all DBs)
  keesync about                Show version, author, license, and project links`)
}

func cmdAbout() {
	fmt.Printf("KeeSync v%s\n", strings.TrimPrefix(version, "v"))
	fmt.Println("Private, local-network sync for your KeePass vaults across Android, Linux, and macOS — no cloud required.")
	fmt.Println()
	fmt.Println("  Author:   Francesco Guarnieri (@sisco70)")
	fmt.Println("  License:  Apache License 2.0")
	fmt.Println("  GitHub:   https://github.com/sisco70/keesync")
	fmt.Println("  Ko-fi:    https://ko-fi.com/sisco70")
}

func cmdPair(args []string) {
	var uri string
	flagArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		uri = args[0]
		flagArgs = args[1:]
	}

	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	hostFlag := fs.String("host", "", "server hostname or IP (default port 8443)")
	pinFlag := fs.String("pin", "", "short 8-char single-use pairing PIN (XXXX-XXXX)")
	db := fs.String("db", "", "database ID on server (default: main)")
	vaultAlias := fs.String("vault", "", "alias for --db")
	file := fs.String("file", "", "local .kdbx file path")
	hostname, _ := os.Hostname()
	device := fs.String("device", "", "device name shown in server metadata")
	_ = fs.Parse(flagArgs)

	reader := bufio.NewReader(os.Stdin)
	prompt := func(label, def string) string {
		if def != "" {
			fmt.Printf("%s [%s]: ", label, def)
		} else {
			fmt.Printf("%s: ", label)
		}
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if line == "" {
			return def
		}
		return line
	}

	var info *config.PairingInfo
	var err error

	if strings.TrimSpace(*hostFlag) != "" || strings.TrimSpace(*pinFlag) != "" {
		normHost := config.NormalizeHost(strings.TrimSpace(*hostFlag))
		if normHost == "" {
			normHost = config.NormalizeHost(prompt("Server hostname or IP (default port 8443)", ""))
		}
		pin := strings.TrimSpace(*pinFlag)
		if pin == "" {
			pin = prompt("Short PIN (XXXX-XXXX)", "")
		}
		fp, perr := client.ProbeServerFingerprint(normHost, 3*time.Second)
		if perr != nil {
			log.Fatalf("cannot reach server %s: %v", normHost, perr)
		}
		verifyCode := strings.ToUpper(fp[:4] + "-" + fp[4:8])
		confirm := prompt(fmt.Sprintf("Verify server code [%s] matches server? (y/N)", verifyCode), "n")
		if !strings.EqualFold(confirm, "y") && !strings.EqualFold(confirm, "yes") {
			log.Fatal("pairing aborted by user")
		}
		ex, xerr := client.ExchangePIN(context.Background(), normHost, fp, pin)
		if xerr != nil {
			log.Fatalf("PIN pairing failed: %v", xerr)
		}
		info = &config.PairingInfo{
			Host:        normHost,
			Fingerprint: fp,
			Token:       ex.Token,
			Subnet:      ex.Subnet,
		}
	} else {
		if strings.TrimSpace(uri) == "" {
			uri = prompt("Pairing URI (keesync://pair?...)", "")
		}
		info, err = config.ParsePairingURI(uri)
		if err != nil {
			log.Fatalf("pair error: %v", err)
		}
	}

	dbID := strings.TrimSpace(*db)
	if dbID == "" {
		dbID = strings.TrimSpace(*vaultAlias)
	}
	if dbID == "" {
		if *file == "" {
			dbID = prompt("Database ID", "main")
		} else {
			dbID = "main"
		}
	}
	localPath := strings.TrimSpace(*file)
	if localPath == "" {
		localPath = prompt("Local .kdbx file path", "")
	}
	if localPath == "" {
		log.Fatal("local .kdbx file path is required")
	}
	devName := strings.TrimSpace(*device)
	if devName == "" {
		if *file == "" {
			devName = prompt("Device name", hostname)
		} else {
			devName = hostname
		}
	}

	absFile, err := filepath.Abs(expandHome(localPath))
	if err != nil {
		log.Fatalf("invalid file path: %v", err)
	}

	cfg := &config.Config{
		Host:        info.Host,
		Fingerprint: info.Fingerprint,
		Token:       info.Token,
		Subnet:      info.Subnet,
		DefaultDir:  filepath.Dir(absFile),
		Databases:   map[string]string{dbID: absFile},
		DeviceName:  devName,
	}

	cli := client.New(cfg.Host, cfg.Fingerprint, cfg.Token, 3*time.Second)
	if err := cli.Health(context.Background()); err != nil {
		log.Fatalf("failed to reach server at %s (check local network & TLS pin): %v", cfg.Host, err)
	}

	if err := config.SaveConfig(cfg); err != nil {
		log.Fatalf("save config: %v", err)
	}
	fmt.Printf("Paired with server %s (database=%s, file=%s, device=%s)\n", cfg.Host, dbID, absFile, cfg.DeviceName)

	res, err := syncer.New(cfg).SyncDatabase(context.Background(), dbID)
	if err != nil {
		log.Fatalf("initial sync failed: %v", err)
	}
	fmt.Printf("Initial sync outcome: %s\n", res.Outcome)
}

func cmdSync() {
	cfg := mustLoadConfig()
	results, err := syncer.New(cfg).SyncAll(context.Background())
	if err != nil {
		log.Fatalf("sync failed: %v", err)
	}
	for _, res := range results {
		fmt.Printf("[%s] Outcome: %s\n", res.DatabaseID, res.Outcome)
		if res.ConflictFile != "" {
			fmt.Printf("  CONFLICT detected! Saved as %s. Run 'keesync resolve' to merge.\n", res.ConflictFile)
		} else if res.PendingRemote > 0 {
			fmt.Printf("  Pending conflicts on server: %d. Run 'keesync resolve' to merge.\n", res.PendingRemote)
		}
	}
}

func cmdStatus() {
	cfg := mustLoadConfig()
	st, _ := config.LoadState()
	fmt.Printf("Server:     %s\n", cfg.Host)
	fmt.Printf("Device:     %s\n", cfg.DeviceName)

	cli := client.New(cfg.Host, cfg.Fingerprint, cfg.Token, 2*time.Second)
	for _, dbID := range cfg.SortedDatabaseIDs() {
		localFile := cfg.Databases[dbID]
		dbSt := st.Databases[dbID]
		fmt.Printf("\nDatabase [%s] (%s)\n", dbID, localFile)
		fmt.Printf("  Base hash:  %s\n", shortHash(dbSt.BaseSHA256))
		if !dbSt.LastSyncAt.IsZero() {
			fmt.Printf("  Last sync:  %s\n", dbSt.LastSyncAt.Local().Format(time.RFC3339))
		}
		if b, err := os.ReadFile(localFile); err == nil {
			sum := sha256.Sum256(b)
			lh := hex.EncodeToString(sum[:])
			fmt.Printf("  Local hash: %s (dirty=%v)\n", shortHash(lh), lh != dbSt.BaseSHA256)
		} else {
			fmt.Printf("  Local file: missing\n")
		}
		meta, err := cli.GetMeta(context.Background(), dbID)
		if err != nil {
			fmt.Printf("  Remote:     unreachable or not initialized (%v)\n", err)
		} else {
			fmt.Printf("  Remote:     %s (updated_by=%s, conflicts=%d)\n", shortHash(meta.SHA256), meta.UpdatedBy, meta.ConflictsCount)
		}
	}
}

func cmdResolve() {
	cfg := mustLoadConfig()
	if err := syncer.New(cfg).ResolveInteractive(context.Background()); err != nil {
		log.Fatalf("resolve failed: %v", err)
	}
}

type fileStat struct {
	modTime time.Time
	size    int64
}

func cmdDaemon(args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	interval := fs.Duration("interval", 15*time.Second, "remote local-network poll interval")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Printf("keesync multi-DB daemon started (interval=%s)", *interval)

	lastStats := map[string]fileStat{}
	pendingDebounce := map[string]time.Time{}

	syncAllNow := func() {
		cfg, err := config.LoadConfig()
		if err != nil || len(cfg.Databases) == 0 {
			return
		}
		results, err := syncer.New(cfg).SyncAll(ctx)
		if err != nil {
			log.Printf("sync error: %v", err)
			return
		}
		for _, res := range results {
			switch res.Outcome {
			case syncer.OutcomePushed, syncer.OutcomePulled:
				log.Printf("[%s] sync: %s (sha=%s)", res.DatabaseID, res.Outcome, shortHash(res.RemoteSHA256))
			case syncer.OutcomeConflict:
				log.Printf("[%s] CONFLICT: saved %s — run 'keesync resolve'", res.DatabaseID, res.ConflictFile)
			}
		}
		for id, p := range cfg.Databases {
			if fi, err := os.Stat(p); err == nil {
				lastStats[id] = fileStat{modTime: fi.ModTime(), size: fi.Size()}
			}
		}
	}

	syncAllNow()

	watchTick := time.NewTicker(1 * time.Second)
	remoteTick := time.NewTicker(*interval)
	defer watchTick.Stop()
	defer remoteTick.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("keesync daemon stopping")
			return
		case <-watchTick.C:
			cfg, err := config.LoadConfig()
			if err != nil {
				continue
			}
			now := time.Now()
			for id, p := range cfg.Databases {
				fi, err := os.Stat(p)
				if err != nil {
					continue
				}
				prev := lastStats[id]
				if !fi.ModTime().Equal(prev.modTime) || fi.Size() != prev.size {
					lastStats[id] = fileStat{modTime: fi.ModTime(), size: fi.Size()}
					pendingDebounce[id] = now.Add(800 * time.Millisecond)
				}
				if due, ok := pendingDebounce[id]; ok && now.After(due) {
					delete(pendingDebounce, id)
					res, serr := syncer.New(cfg).SyncDatabase(ctx, id)
					if serr != nil {
						log.Printf("[%s] sync error: %v", id, serr)
					} else if res.Outcome == syncer.OutcomePushed || res.Outcome == syncer.OutcomePulled {
						log.Printf("[%s] sync: %s (sha=%s)", id, res.Outcome, shortHash(res.RemoteSHA256))
					}
					if fi2, err := os.Stat(p); err == nil {
						lastStats[id] = fileStat{modTime: fi2.ModTime(), size: fi2.Size()}
					}
				}
			}
		case <-remoteTick.C:
			syncAllNow()
		}
	}
}

func mustLoadConfig() *config.Config {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("not paired yet (run 'keesync pair'): %v", err)
	}
	return cfg
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	if h == "" {
		return "<none>"
	}
	return h
}
