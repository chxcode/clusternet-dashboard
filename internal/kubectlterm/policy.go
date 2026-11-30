// Package kubectlterm runs kubectl for an operator of the dashboard against
// one child cluster. It is a command window, not a shell: one kubectl command
// per line, no pipes, and nothing that reads or writes files on the dashboard
// host or points kubectl at another cluster or identity.
package kubectlterm

import (
	"errors"
	"slices"
	"strings"
)

// Command is one accepted kubectl invocation.
type Command struct {
	Args     []string // for the kubectl binary, without the program name
	Verb     string
	Mutating bool // can change the child cluster
	Confirm  bool // ask the operator before running it
}

var (
	errNotKubectl = errors.New("这里只能运行 kubectl 命令，例如：kubectl get pods -A。输入 help 查看说明")
	errShell      = errors.New("不支持管道、重定向、变量和命令替换。每行运行一条 kubectl 命令，筛选请用 -l、--field-selector 或 -o jsonpath")
	errQuote      = errors.New("引号没有闭合")
	errFlagFirst  = errors.New("子命令前面只能写 -n、--namespace、--request-timeout 和 -v。其他参数请写在子命令后面，例如 kubectl get pods -A -o wide")
	// The same sentence serves both refusals of "--".
	errSeparator   = errors.New("这里的 -- 有歧义：它前面的参数可能把 -- 当成自己的值。请把那个参数写成 --参数=值，或者挪到更前面")
	errNoSeparator = errors.New("这个子命令不支持 --。在容器里运行命令请用 kubectl exec <pod> -- <命令>")
)

// split breaks a line into arguments the way a shell quotes them, and expands
// nothing. Shell syntax outside quotes is refused instead of passed on, so a
// line never does something else than it would in a terminal.
func split(line string) ([]string, error) {
	var args []string
	var current strings.Builder
	started := false
	quote := rune(0)
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				current.WriteRune(r)
			}
		case quote == '"':
			switch {
			case r == '"':
				quote = 0
			case r == '\\' && i+1 < len(runes) && strings.ContainsRune("\"\\$`", runes[i+1]):
				i++
				current.WriteRune(runes[i])
			default:
				current.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == '\\':
			if i+1 == len(runes) {
				return nil, errQuote
			}
			i++
			current.WriteRune(runes[i])
			started = true
		case r == ' ' || r == '\t':
			if started {
				args = append(args, current.String())
				current.Reset()
				started = false
			}
		case strings.ContainsRune("|&;<>`$", r) || r < ' ':
			return nil, errShell
		default:
			current.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errQuote
	}
	if started {
		args = append(args, current.String())
	}
	return args, nil
}

// Subcommands that talk to the child's API only. Left out on purpose: cp,
// proxy and port-forward use files or ports of the dashboard host, plugin
// runs other programs, config and kustomize read local files.
var verbs = map[string]bool{
	"get": true, "describe": true, "logs": true, "top": true, "explain": true, "events": true, "api-resources": true,
	"api-versions": true, "version": true, "cluster-info": true, "auth": true, "wait": true, "diff": true, "help": true,
	"exec": true, "attach": true,
	"delete": true, "edit": true, "apply": true, "create": true, "replace": true, "patch": true, "scale": true,
	"autoscale": true, "rollout": true, "label": true, "annotate": true, "set": true, "expose": true, "run": true,
	"debug": true, "cordon": true, "uncordon": true, "drain": true, "taint": true, "certificate": true,
}

var mutating = map[string]bool{
	"delete": true, "edit": true, "apply": true, "create": true, "replace": true, "patch": true, "scale": true,
	"autoscale": true, "label": true, "annotate": true, "set": true, "expose": true, "run": true, "debug": true,
	"cordon": true, "uncordon": true, "drain": true, "taint": true, "certificate": true,
}

// Flags that would aim kubectl at another server or identity, or make it
// read or write a file on the dashboard host.
var deniedFlags = map[string]string{
	"kubeconfig": "target", "server": "target", "cluster": "target", "context": "target", "user": "target", "token": "target",
	"as": "target", "as-group": "target", "as-uid": "target", "as-user-extra": "target", "username": "target", "password": "target",
	"certificate-authority": "target", "client-certificate": "target", "client-key": "target",
	"insecure-skip-tls-verify": "target", "tls-server-name": "target", "proxy-url": "target",
	"kustomize": "file", "from-file": "file", "from-env-file": "file", "cert": "file", "key": "file", "patch-file": "file",
	"output-directory": "file", "cache-dir": "file", "profile-output": "file", "log-file": "file", "log-dir": "file",
	"custom": "file", "kuberc": "file",
}

func denied(kind, flag string) error {
	if kind == "target" {
		return errors.New("不支持 " + flag + "：这个窗口只连接当前选中的子集群，身份由看台决定")
	}
	return errors.New("不支持 " + flag + "：这个窗口不读写看台所在机器上的文件。需要提交 YAML 时用 -f - 然后粘贴内容，按 Ctrl-D 结束")
}

// checkOutput refuses the formats that take their template from a file:
// go-template-file and its alias templatefile, jsonpath-file and
// custom-columns-file. kubectl prints such a file where it is no template.
func checkOutput(format string) error {
	if name, _, _ := strings.Cut(format, "="); strings.Contains(name, "file") {
		return denied("file", "-o "+name)
	}
	return nil
}

// kubectl decides with the definition of each flag whether it takes the next
// argument as its value. This package does not know the definitions, so it
// reads every argument that starts with a dash as a flag, which errs towards
// refusing. Three things relax a command instead: "--", a help flag and a
// dry run. They only count where the argument in front of them cannot be a
// flag that takes them as its value.
func mayBeValue(args []string, i int) bool {
	if i == 0 {
		return false
	}
	prev := args[i-1]
	return strings.HasPrefix(prev, "-") && prev != "-" && !strings.Contains(prev, "=")
}

// plainSwitch reports the switches of exec, run and debug that are commonly
// written right in front of "--" and take no value in any of them.
func plainSwitch(arg string) bool {
	if slices.Contains([]string{"--stdin", "--tty", "--quiet", "--rm", "--attach", "--command", "--privileged"}, arg) {
		return true
	}
	return len(arg) > 1 && !strings.HasPrefix(arg, "--") && strings.Trim(arg[1:], "itq") == ""
}

// Parse accepts one line and decides whether kubectl may run it.
func Parse(line string) (Command, error) {
	args, err := split(line)
	if err != nil {
		return Command{}, err
	}
	if len(args) > 0 && slices.Contains([]string{"kubectl", "kc", "k"}, args[0]) {
		args = args[1:]
	}
	if len(args) == 0 {
		return Command{}, errNotKubectl
	}
	cmd := Command{Args: args}

	// The subcommand is the first word that is not a flag or a flag's value.
	// kubectl skips the word after any flag it does not know there, so only
	// the flags whose shape is known may come first: otherwise this package
	// and kubectl could settle on different subcommands.
	verbAt := -1
	for i := 0; i < len(args) && verbAt < 0; i++ {
		name, _, attached := strings.Cut(args[i], "=")
		switch {
		case !strings.HasPrefix(args[i], "-"):
			verbAt = i
		case args[i] == "-h" || args[i] == "--help":
		case slices.Contains([]string{"-n", "--namespace", "--request-timeout", "-v", "--v"}, name):
			if !attached {
				i++
			}
		default:
			if kind := deniedFlags[strings.ReplaceAll(strings.TrimPrefix(name, "--"), "_", "-")]; kind != "" && strings.HasPrefix(name, "--") {
				return Command{}, denied(kind, name)
			}
			return Command{}, errFlagFirst
		}
	}
	if verbAt >= 0 {
		if !verbs[args[verbAt]] {
			return Command{}, errNotKubectl
		}
		cmd.Verb = args[verbAt]
	}

	// Arguments after "--" run inside the child, not here.
	end := len(args)
	for i := verbAt + 1; i < len(args) && verbAt >= 0; i++ {
		if args[i] != "--" {
			continue
		}
		switch {
		case !slices.Contains([]string{"exec", "run", "debug", "create"}, cmd.Verb):
			return Command{}, errNoSeparator
		case mayBeValue(args, i) && (cmd.Verb == "create" || !plainSwitch(args[i-1])):
			return Command{}, errSeparator
		}
		end = i
		break
	}

	help, dryRun := false, false
	for i := 0; i < end; i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			continue
		}
		if arg == "-h" || arg == "--help" {
			help = help || !mayBeValue(args, i)
			continue
		}
		next := ""
		if i+1 < end {
			next = args[i+1]
		}
		if strings.HasPrefix(arg, "--") {
			name, value, attached := strings.Cut(arg[2:], "=")
			// kubectl reads --from_file as --from-file.
			name = strings.ReplaceAll(name, "_", "-")
			if !attached {
				value = next
			}
			switch {
			case name == "profile" && cmd.Verb == "debug":
			case name == "profile":
				return Command{}, denied("file", "--profile")
			case deniedFlags[name] != "":
				return Command{}, denied(deniedFlags[name], "--"+name)
			case name == "filename" && value != "-":
				return Command{}, denied("file", "--filename")
			case name == "output":
				if err := checkOutput(value); err != nil {
					return Command{}, err
				}
			case name == "dry-run" && !mayBeValue(args, i):
				dryRun = !attached || value == "client" || value == "server"
			}
			continue
		}
		// One or more short flags. The first one that takes a value ends them.
		letters := arg[1:]
	shorts:
		for at, letter := range letters {
			value := strings.TrimPrefix(letters[at+1:], "=")
			if value == "" {
				value = next
			}
			switch {
			case letter == 'k':
				return Command{}, denied("file", "-k")
			case letter == 's':
				return Command{}, denied("target", "-s")
			case letter == 'f' && cmd.Verb == "logs": // follow
			case letter == 'f':
				if value != "-" {
					return Command{}, denied("file", "-f")
				}
				break shorts
			case letter == 'o':
				if err := checkOutput(value); err != nil {
					return Command{}, err
				}
				break shorts
			case strings.ContainsRune("nlcLver", letter) || (letter == 'p' && cmd.Verb != "logs"):
				break shorts
			}
		}
	}
	if verbAt < 0 {
		if !help {
			return Command{}, errNotKubectl
		}
		cmd.Verb = "help"
	}

	// rollout and auth change the child with some of their subcommands only.
	sub := ""
	if (cmd.Verb == "rollout" || cmd.Verb == "auth") && verbAt+1 < end {
		if sub = args[verbAt+1]; strings.HasPrefix(sub, "-") && !help {
			return Command{}, errors.New("请把子命令紧跟在 " + cmd.Verb + " 后面，其他参数写在它之后，例如 kubectl rollout status deploy/web -n infra")
		}
	}
	switch {
	case help:
	case mutating[cmd.Verb]:
		cmd.Mutating = true
	case cmd.Verb == "rollout":
		cmd.Mutating = slices.Contains([]string{"restart", "undo", "pause", "resume"}, sub)
	case cmd.Verb == "auth":
		cmd.Mutating = sub == "reconcile"
	}
	// Saving in the editor is the confirmation of an edit.
	cmd.Confirm = cmd.Mutating && !dryRun && cmd.Verb != "edit"
	return cmd, nil
}

// ChangesChild reports whether a read-only session must refuse the command
// before it starts. The API proxy refuses the requests in any case.
func (c Command) ChangesChild() bool {
	return c.Mutating || c.Verb == "exec" || c.Verb == "attach"
}

// Summary describes the command for the audit log without the values an
// operator may have typed as secrets. Only the values of flags that are known
// to be harmless are kept; any other flag is recorded without its value, and
// so is everything after "--".
func (c Command) Summary() string {
	var out []string
	keep := map[string]bool{"-n": true, "--namespace": true, "-l": true, "--selector": true, "-o": true, "--output": true,
		"-c": true, "--container": true, "--replicas": true, "--grace-period": true, "--tail": true, "--since": true,
		"--field-selector": true, "--dry-run": true, "--cascade": true, "--timeout": true, "-f": true, "--filename": true,
		"--type": true, "--for": true, "--to-revision": true, "--request-timeout": true}
	// Switches without a value: the word after them is not theirs.
	plain := map[string]bool{"--force": true, "--all": true, "--all-namespaces": true, "--now": true, "--wait": true, "--watch": true,
		"--overwrite": true, "--recursive": true, "--ignore-not-found": true, "--show-labels": true, "--no-headers": true,
		"--previous": true, "--follow": true, "--stdin": true, "--tty": true, "--rm": true, "--server-side": true,
		"--force-conflicts": true, "--prune": true, "--help": true, "--ignore-daemonsets": true, "--delete-emptydir-data": true}
	// Letters that are switches. -f and -p take a value except with logs.
	switches := "ARitqwh"
	if c.Verb == "logs" {
		switches += "fp"
	}
	for i := 0; i < len(c.Args); i++ {
		arg := c.Args[i]
		name, _, attached := strings.Cut(arg, "=")
		next := i+1 < len(c.Args) && (!strings.HasPrefix(c.Args[i+1], "-") || c.Args[i+1] == "-")
		switch {
		case arg == "--":
			return strings.Join(append(out, "--", "…"), " ")
		case !strings.HasPrefix(arg, "-") && attached: // KEY=value of set env, label, annotate
			out = append(out, name+"=…")
		case !strings.HasPrefix(arg, "-") || arg == "-":
			out = append(out, arg)
		case attached && keep[name]:
			out = append(out, arg)
		case attached:
			out = append(out, name+"=…")
		case keep[arg] && next && !(arg == "-f" && c.Verb == "logs"):
			out = append(out, arg, c.Args[i+1])
			i++
		case plain[arg] || (!strings.HasPrefix(arg, "--") && strings.Trim(arg[1:], switches) == ""):
			out = append(out, arg)
		case !strings.HasPrefix(arg, "--") && len(arg) > 2: // a short flag with its value attached
			out = append(out, arg[:2]+"…")
		case next:
			out = append(out, arg, "…")
			i++
		default:
			out = append(out, arg)
		}
	}
	summary := strings.Join(out, " ")
	if len(summary) > 240 {
		summary = strings.ToValidUTF8(summary[:240], "") + "…"
	}
	return summary
}
