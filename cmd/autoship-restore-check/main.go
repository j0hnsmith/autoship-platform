// Command autoship-restore-check proves that the apps' backups can be restored.
//
//	go run ./cmd/autoship-restore-check [flags] [<registry file>]
//
// The nightly workflow .github/workflows/restore-check.yml runs it.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/j0hnsmith/autoship-platform/internal/restorecheck"
	"github.com/j0hnsmith/autoship-platform/internal/validate"
)

const (
	keyIDVar  = "BACKUP_READ_ACCESS_KEY_ID"
	secretVar = "BACKUP_READ_SECRET_ACCESS_KEY"
)

const usage = `usage: autoship-restore-check [flags] [<registry file>]

For each active app in the namespaces registry (default: namespaces.yaml) that
has a backup bucket: restore the newest backup, run PRAGMA integrity_check on
it, and report the backup's age. Fails when any of that fails, when a backup is
older than the app's backup_max_age, and when no app was checked at all. It only
reads the buckets.

First it wakes those apps: it requests https://<fly_app>.fly.dev/healthz once
for each, all at the same time, and then waits once (-wait), so that an app that
writes when it starts has a fresh backup. An app that does not answer, or whose
fly_app is still blank, gets a warning, and its backup is checked all the same.

The read-only key comes from the environment variables
` + keyIDVar + ` and ` + secretVar + `.

flags:
`

const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, outside{sleep: sleep})
	stop()
	os.Exit(code)
}

// outside is what the tests replace: the network and the clock.
type outside struct {
	transport http.RoundTripper // nil is the network
	sleep     func(context.Context, time.Duration)
}

// sleep waits, but no longer than until the run is cancelled.
func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, world outside) int {
	flags := flag.NewFlagSet("autoship-restore-check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}
	endpoint := flags.String("endpoint", restorecheck.TigrisEndpoint, "the S3 endpoint; only the tests use another one")
	litestream := flags.String("litestream", "litestream", "the litestream program")
	timeout := flags.Duration("timeout", 15*time.Minute, "time limit for checking one app's backup")
	wait := flags.Duration("wait", 3*time.Minute, "how long to wait between waking the apps and reading their backups")
	wakeAddress := flags.String("wake-address", restorecheck.FlyAddress, "where the apps are, each at its name in front of this host; only the tests use another one")
	if flags.Parse(args) != nil {
		return exitUsage
	}
	if flags.NArg() > 1 || *timeout <= 0 || *wait < 0 {
		flags.Usage()
		return exitUsage
	}
	registry := "namespaces.yaml"
	if flags.NArg() == 1 {
		registry = flags.Arg(0)
	}

	checker, err := restorecheck.New(restorecheck.Checker{
		Endpoint:        *endpoint,
		AccessKeyID:     getenv(keyIDVar),
		SecretAccessKey: getenv(secretVar),
		Litestream:      *litestream,
		Timeout:         *timeout,
		Transport:       world.transport,
	})
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
		return exitUsage
	}
	waker, err := restorecheck.NewWaker(*wakeAddress, world.transport)
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
		return exitUsage
	}

	out := output{w: stdout, github: getenv("GITHUB_ACTIONS") == "true"}
	apps, report := validate.Registry(registry)
	if len(report.Errors) > 0 {
		for _, e := range report.Errors {
			out.error(e)
		}
		return exitFailed
	}

	var noKey error
	if checker.AccessKeyID == "" || checker.SecretAccessKey == "" {
		noKey = fmt.Errorf("the read-only key is missing: set both %s and %s", keyIDVar, secretVar)
	}
	var good, failed, skipped int
	var toCheck []validate.RegistryApp
	for _, app := range apps {
		name := fullName(app)
		switch {
		case app.Status != "active":
			fmt.Fprintf(stdout, "not checked: %s: its status is %s\n", name, app.Status)
		case app.IsBlank("backup_bucket"):
			skipped++
			out.warning(fmt.Sprintf("skipped: %s: its backup is NOT checked, because its backup_bucket is still blank (TODO) in the registry", name))
		case app.BackupBucket == "":
			fmt.Fprintf(stdout, "not checked: %s: it has no database\n", name)
		default:
			toCheck = append(toCheck, app)
		}
	}

	// Without the key no backup is read, so there is no reason to wake an app.
	if noKey == nil && wake(ctx, waker, toCheck, out) > 0 && *wait > 0 {
		fmt.Fprintf(stdout, "waiting %s for the apps to write and copy their backups\n", *wait)
		world.sleep(ctx, *wait)
	}

	for _, app := range toCheck {
		name := fullName(app)
		var newest time.Time
		var result string
		err := noKey
		if err == nil {
			newest, err = checker.Check(ctx, app.BackupBucket)
		}
		if err == nil {
			result, err = verdict(newest, app.BackupMaxAge)
		}
		if err != nil {
			failed++
			out.error(fmt.Sprintf("FAILED: %s: bucket %s: %s", name, app.BackupBucket, oneLine(err)))
			continue
		}
		good++
		fmt.Fprintf(stdout, "ok: %s: bucket %s: %s\n", name, app.BackupBucket, result)
	}

	fmt.Fprintf(stdout, "backups checked: %d, of which good: %d, failed: %d; apps skipped for a blank: %d\n", good+failed, good, failed, skipped)
	if good+failed == 0 {
		out.error("NOTHING WAS CHECKED, so this run proves nothing about any backup. " +
			"Fill in a backup_bucket in the registry; until then the nightly run can be turned off with: gh workflow disable restore-check.yml")
		return exitFailed
	}
	if failed > 0 {
		return exitFailed
	}
	return exitOK
}

// wake requests every app once, says which did not answer, and returns how many
// were requested. Only a backup's own age decides whether the run fails.
func wake(ctx context.Context, waker *restorecheck.Waker, apps []validate.RegistryApp, out output) (requested int) {
	statuses := make([]int, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		if app.FlyApp == "" {
			continue
		}
		requested++
		wg.Go(func() { statuses[i] = waker.Wake(ctx, app.FlyApp) })
	}
	wg.Wait()

	const still = "its backup is still checked, but may hold nothing fresh"
	for i, app := range apps {
		name := fullName(app)
		switch {
		case app.FlyApp == "":
			out.warning(fmt.Sprintf("not woken: %s: its fly_app is still blank (TODO) in the registry; %s", name, still))
		case statuses[i] == 0:
			out.warning(fmt.Sprintf("maybe not awake: %s: it did not answer; %s", name, still))
		case statuses[i] != http.StatusOK:
			out.warning(fmt.Sprintf("maybe not awake: %s: it answered with status %d, not 200; %s", name, statuses[i], still))
		default:
			fmt.Fprintf(out.w, "awake: %s: it answered\n", name)
		}
	}
	return requested
}

func fullName(app validate.RegistryApp) string { return app.Namespace + "/" + app.Name }

// verdict judges a backup that was restored and checked by the time of its
// newest change. No limit (0) means that the age is only reported.
func verdict(newest time.Time, limit time.Duration) (string, error) {
	exact := max(time.Since(newest), 0)
	age := fmt.Sprintf("its newest change is %s old (%s)", exact.Truncate(time.Second), newest.Format(time.RFC3339))
	if limit == 0 {
		return "restored, integrity_check ok; " + age + "; no backup_max_age set", nil
	}
	if exact > limit {
		return "", fmt.Errorf("the backup is too old: %s, and backup_max_age is %s", age, limit)
	}
	return fmt.Sprintf("restored, integrity_check ok; %s; backup_max_age is %s", age, limit), nil
}

func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

// output prints findings, on GitHub as annotations that show on the run's page.
type output struct {
	w      io.Writer
	github bool
}

func (o output) error(s string)   { o.print("error", s) }
func (o output) warning(s string) { o.print("warning", s) }

func (o output) print(level, s string) {
	if o.github {
		s = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
		fmt.Fprintf(o.w, "::%s::%s\n", level, s)
		return
	}
	fmt.Fprintf(o.w, "%s: %s\n", level, s)
}
