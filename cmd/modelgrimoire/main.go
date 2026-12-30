// Command modelgrimoire runs Model Grimoire: the local server and its window,
// or the download and probe commands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"

	"github.com/doatech/modelgrimoire/internal/app"
	"github.com/doatech/modelgrimoire/internal/version"
)

func main() {
	stdout, stderr := app.Output()
	if len(os.Args) > 1 && (os.Args[1] == "download" || os.Args[1] == "probe") {
		os.Exit(command(os.Args[1], os.Args[2:], stdout, stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcpCommand(os.Args[2:], stderr))
	}
	fs := flag.NewFlagSet("modelgrimoire", flag.ExitOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 7788, "port to listen on; a free one is picked if it is taken")
	data := fs.String("data", "", "folder for settings, the database and caches (default: beside the exe, or your own data folder)")
	browser := fs.Bool("browser", false, "open in the default browser instead of the window")
	noGUI := fs.Bool("no-gui", false, "run the server only and print its address")
	debug := fs.Bool("debug", false, "write debug lines to the log; dev tools in the window")
	dev := fs.Bool("dev", false, "serve the UI from web/static on disk (for working on the UI)")
	showVersion := fs.Bool("version", false, "print the version and exit")
	var libraries []string
	fs.Func("library", "add a folder as a library folder as the app starts (may be given again)", func(s string) error {
		libraries = append(libraries, s)
		return nil
	})
	fs.Parse(os.Args[1:])

	if *showVersion {
		fmt.Fprintln(stdout, version.Version)
		return
	}
	link, err := linkArg(fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "Model Grimoire:", err)
		os.Exit(2)
	}

	// Only Windows has the window. Elsewhere the app prints its address
	// unless -browser asks for the browser, as on a server reached through a
	// tunnel no browser is near.
	mode := app.Window
	if runtime.GOOS != "windows" {
		mode = app.Headless
	}
	switch {
	case *noGUI:
		mode = app.Headless
	case *browser:
		mode = app.Browser
	}

	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	err = app.Run(ctx, app.Options{
		Port: *port, DataDir: *data, Mode: mode, Debug: *debug, Dev: *dev,
		Link: link, Libraries: libraries, Stdout: stdout,
	})
	if err != nil {
		fmt.Fprintln(stderr, app.Line(err))
		os.Exit(1)
	}
}

// linkArg returns the modelgrimoire:// link Windows passes when one is opened.
// Anything else is refused rather than handed to the running app, so a
// subcommand (download, probe) is never mistaken for a link.
func linkArg(args []string) (string, error) {
	switch {
	case len(args) == 0:
		return "", nil
	case len(args) == 1 && strings.HasPrefix(strings.ToLower(args[0]), "modelgrimoire://"):
		return args[0], nil
	default:
		return "", fmt.Errorf("unknown command %q; see -help", strings.Join(args, " "))
	}
}

// command runs the download or probe command and answers the exit code: 0
// done, 1 failed (with the sentence the UI would show), 2 a usage mistake.
func command(name string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var to, data *string
	if name == "download" {
		to = fs.String("to", "", "the folder the file goes to (default: the working folder)")
		data = fs.String("data", "", "the data folder whose settings apply (default: the app's)")
	}
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: ModelGrimoire %s [flags] <link>\n", name)
		fs.PrintDefaults()
	}
	link, err := oneLink(fs, args)
	if err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	c := app.Command{Link: link, Out: stdout}
	run := app.Probe
	if name == "download" {
		c.To, c.DataDir, run = *to, *data, app.Download
	}
	if err := run(ctx, c); err != nil {
		fmt.Fprintln(stderr, "Model Grimoire:", app.Sentence(err))
		return 1
	}
	return 0
}

// mcpCommand serves an assistant on the standard input and output, which
// carry only its messages: what goes wrong goes to stderr.
func mcpCommand(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	data := fs.String("data", "", "the data folder of the app to ask (default: the app's)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: ModelGrimoire mcp [-data folder], started by an assistant")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	if err := app.MCP(ctx, *data, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(stderr, "Model Grimoire:", app.Sentence(err))
		return 1
	}
	return 0
}

// oneLink reads the flags before or after the one link: "download <link>
// -to D" as well as "download -to D <link>".
func oneLink(fs *flag.FlagSet, args []string) (string, error) {
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	rest := fs.Args()
	if len(rest) > 1 {
		if err := fs.Parse(rest[1:]); err != nil {
			return "", err
		}
		rest = append(rest[:1:1], fs.Args()...)
	}
	if len(rest) != 1 {
		fs.Usage()
		return "", errors.New("one link is needed")
	}
	return rest[0], nil
}
