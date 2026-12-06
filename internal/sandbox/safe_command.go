package sandbox

import (
	"runtime"
	"strings"
)

type InteractiveCommandResult struct {
	Interactive bool
	Command     string
	Reason      string
	Suggestion  string
}

type interactiveProgram struct {
	reason            string
	suggestion        string
	windowsSuggestion string
	windowsOnly       bool
}

var interactivePrograms = map[string]interactiveProgram{
	"vim":   {reason: "vim is a full-screen editor that waits for keystrokes", suggestion: "Use a non-interactive edit (the edit_file/write_file tools) or `sed -i`/`printf` to modify files."},
	"vi":    {reason: "vi is a full-screen editor that waits for keystrokes", suggestion: "Use a non-interactive edit (the edit_file/write_file tools) or `sed -i` to modify files."},
	"nvim":  {reason: "nvim is a full-screen editor that waits for keystrokes", suggestion: "Use a non-interactive edit (the edit_file/write_file tools) or `sed -i` to modify files."},
	"nano":  {reason: "nano is a full-screen editor that waits for keystrokes", suggestion: "Use a non-interactive edit (the edit_file/write_file tools) or `sed -i` to modify files."},
	"emacs": {reason: "emacs opens an interactive session", suggestion: "Use `emacs --batch` for scripting, or the edit_file/write_file tools."},
	"pico":  {reason: "pico is a full-screen editor that waits for keystrokes", suggestion: "Use the edit_file/write_file tools or `sed -i`."},
	"less": {
		reason:            "less is a pager that waits for navigation keys",
		suggestion:        "Use `cat`, `head`, or `tail -n N` to print file contents non-interactively.",
		windowsSuggestion: "Use `type` to print file contents non-interactively, or the read_file tool with offset/limit for a partial view.",
	},
	"more": {
		reason:            "more is a pager that waits for navigation keys",
		suggestion:        "Use `cat`, `head`, or `tail -n N` to print file contents non-interactively.",
		windowsSuggestion: "Use `type` to print file contents non-interactively, or the read_file tool with offset/limit for a partial view.",
	},
	"most": {
		reason:            "most is a pager that waits for navigation keys",
		suggestion:        "Use `cat`, `head`, or `tail -n N` to print file contents non-interactively.",
		windowsSuggestion: "Use `type` to print file contents non-interactively, or the read_file tool with offset/limit for a partial view.",
	},
	"top":       {reason: "top runs a live full-screen dashboard until you quit it", suggestion: "Use `ps aux` (optionally `| head`) for a one-shot snapshot.", windowsSuggestion: "Use `tasklist` for a one-shot process snapshot."},
	"htop":      {reason: "htop runs a live full-screen dashboard until you quit it", suggestion: "Use `ps aux` (optionally `| head`) for a one-shot snapshot.", windowsSuggestion: "Use `tasklist` for a one-shot process snapshot."},
	"btop":      {reason: "btop runs a live full-screen dashboard until you quit it", suggestion: "Use `ps aux` (optionally `| head`) for a one-shot snapshot.", windowsSuggestion: "Use `tasklist` for a one-shot process snapshot."},
	"btm":       {reason: "btm runs a live full-screen dashboard until you quit it", suggestion: "Use `ps aux` for a one-shot snapshot.", windowsSuggestion: "Use `tasklist` for a one-shot process snapshot."},
	"watch":     {reason: "watch re-runs a command on a loop until interrupted", suggestion: "Run the underlying command once instead of wrapping it in `watch`."},
	"python":    {reason: "python with no script drops into an interactive REPL", suggestion: "Run `python script.py` or `python -c '<code>'`."},
	"python3":   {reason: "python3 with no script drops into an interactive REPL", suggestion: "Run `python3 script.py` or `python3 -c '<code>'`."},
	"node":      {reason: "node with no script drops into an interactive REPL", suggestion: "Run `node script.js` or `node -e '<code>'`."},
	"irb":       {reason: "irb is the interactive Ruby REPL", suggestion: "Run `ruby script.rb` or `ruby -e '<code>'`."},
	"ruby":      {reason: "ruby with no script may drop into an interactive session", suggestion: "Run `ruby script.rb` or `ruby -e '<code>'`."},
	"pry":       {reason: "pry is an interactive Ruby REPL", suggestion: "Run `ruby script.rb` instead."},
	"php":       {reason: "php with no script (-a) opens an interactive shell", suggestion: "Run `php script.php` or `php -r '<code>'`."},
	"ghci":      {reason: "ghci is the interactive Haskell REPL", suggestion: "Use `runghc script.hs` instead."},
	"psql":      {reason: "psql opens an interactive SQL prompt", suggestion: "Pass a query with `psql -c '<sql>'` or a file with `psql -f file.sql`."},
	"mysql":     {reason: "mysql opens an interactive SQL prompt", suggestion: "Pass a query with `mysql -e '<sql>'` or a file with `mysql < file.sql`."},
	"sqlite3":   {reason: "sqlite3 with no SQL opens an interactive prompt", suggestion: "Pass SQL inline: `sqlite3 db.sqlite '<sql>'`."},
	"redis-cli": {reason: "redis-cli with no command opens an interactive prompt", suggestion: "Pass the command inline: `redis-cli GET key`."},
	"mongo":     {reason: "mongo opens an interactive shell", suggestion: "Pass `--eval '<js>'` or a script file."},
	"mongosh":   {reason: "mongosh opens an interactive shell", suggestion: "Pass `--eval '<js>'` or a script file."},
	"ssh":       {reason: "ssh with no remote command opens an interactive login shell", suggestion: "Append the command to run remotely: `ssh host 'command'`."},
	"telnet":    {reason: "telnet opens an interactive session", suggestion: "Use `curl`/`nc` with piped input for scripted access."},
	"ftp":       {reason: "ftp opens an interactive session", suggestion: "Use `curl`/`wget` for scripted transfers."},
	"sftp":      {reason: "sftp opens an interactive session", suggestion: "Use `scp` for scripted transfers."},
	"gdb":       {reason: "gdb opens an interactive debugger prompt", suggestion: "Use `gdb -batch -ex '<cmd>'` for scripted debugging."},
	"lldb":      {reason: "lldb opens an interactive debugger prompt", suggestion: "Use `lldb --batch -o '<cmd>'` for scripted debugging."},
	"fzf":       {reason: "fzf is an interactive fuzzy finder", suggestion: "Use `grep`/`rg` to filter non-interactively."},
	"peco":      {reason: "peco is an interactive selector", suggestion: "Use `grep`/`rg` to filter non-interactively."},
	"notepad":   {reason: "notepad opens a GUI editor", suggestion: "Use the edit_file/write_file tools instead.", windowsOnly: true},
}

var nonInteractiveREPLFlags = map[string][]string{
	"python":  {"-c", "-m"},
	"python3": {"-c", "-m"},
	"node":    {"-e", "--eval", "-p", "--print", "-v", "--check", "-h"},
	"ruby":    {"-e"},
	"php":     {"-r", "-f"},
	"psql":    {"-c", "--command", "-f", "--file", "-l", "--list"},
	"mysql":   {"-e", "--execute"},
	"mongo":   {"--eval", "-f", "--file"},
	"mongosh": {"--eval", "-f", "--file"},
}

var infoExitFlags = map[string]bool{
	"--version": true,
	"--help":    true,
}

var interactiveSegments = []struct {
	match             string
	command           string
	reason            string
	suggestion        string
	windowsSuggestion string
}{
	{match: "git rebase -i", command: "git rebase -i", reason: "interactive rebase opens an editor for the todo list", suggestion: "Use a non-interactive rebase (`git rebase <base>`) or scripted `git rebase --onto`, and resolve via `git rebase --continue`."},
	{match: "git rebase --interactive", command: "git rebase -i", reason: "interactive rebase opens an editor for the todo list", suggestion: "Use a non-interactive rebase (`git rebase <base>`)."},
	{match: "git add -i", command: "git add -i", reason: "interactive add opens a selection prompt", suggestion: "Stage paths explicitly: `git add <path>`."},
	{match: "git add -p", command: "git add -p", reason: "interactive patch staging opens a prompt", suggestion: "Stage paths explicitly: `git add <path>`."},
	{match: "git commit -p", command: "git commit -p", reason: "interactive patch commit opens a prompt", suggestion: "Stage with `git add <path>` then `git commit -m`."},
	{match: "tail -f", command: "tail -f", reason: "tail -f follows a file forever", suggestion: "Use `tail -n N <file>` for a bounded read.", windowsSuggestion: "Read the file with the read_file tool (offset/limit), or `type <file>` for the whole file."},
	{match: "tail --follow", command: "tail -f", reason: "tail --follow follows a file forever", suggestion: "Use `tail -n N <file>` for a bounded read.", windowsSuggestion: "Read the file with the read_file tool (offset/limit), or `type <file>` for the whole file."},
	{match: "journalctl -f", command: "journalctl -f", reason: "journalctl -f streams logs forever", suggestion: "Use `journalctl -n N` for a bounded read."},
	{match: "kubectl logs -f", command: "kubectl logs -f", reason: "kubectl logs -f streams logs forever", suggestion: "Drop -f and use `kubectl logs --tail=N`."},
	{match: "docker logs -f", command: "docker logs -f", reason: "docker logs -f streams logs forever", suggestion: "Drop -f and use `docker logs --tail N`."},
	{match: "docker attach", command: "docker attach", reason: "docker attach joins an interactive container session", suggestion: "Use `docker exec <id> <command>` for one-shot execution."},
}

func DetectInteractiveCommand(command string, goos string) InteractiveCommandResult {
	command = strings.TrimSpace(command)
	if command == "" {
		return InteractiveCommandResult{}
	}
	if goos == "" {
		goos = runtime.GOOS
	}

	normalized := normalizeWhitespace(command)

	for _, segment := range splitShellSegments(normalized) {
		body := strings.ToLower(commandBody(strings.Fields(segment)))
		for _, seg := range interactiveSegments {
			if body == seg.match || strings.HasPrefix(body, seg.match+" ") {
				suggestion := seg.suggestion
				if goos == "windows" && seg.windowsSuggestion != "" {
					suggestion = seg.windowsSuggestion
				}
				return InteractiveCommandResult{
					Interactive: true,
					Command:     seg.command,
					Reason:      seg.reason,
					Suggestion:  suggestion,
				}
			}
		}
	}

	for _, segment := range splitShellSegments(normalized) {
		fields := strings.Fields(segment)
		first := firstProgram(fields)
		if first == "" {
			continue
		}
		if payload := shellDashCPayload(first, fields); payload != "" {
			if inner := DetectInteractiveCommand(payload, goos); inner.Interactive {
				return inner
			}
			continue
		}
		program, ok := interactivePrograms[first]
		if !ok {
			continue
		}
		if program.windowsOnly && goos != "windows" {
			continue
		}
		if hasNonInteractiveFlag(first, fields) {
			continue
		}
		suggestion := program.suggestion
		if goos == "windows" && program.windowsSuggestion != "" {
			suggestion = program.windowsSuggestion
		}
		return InteractiveCommandResult{
			Interactive: true,
			Command:     first,
			Reason:      program.reason,
			Suggestion:  suggestion,
		}
	}

	// See #473.
	for _, fields := range astCommandFields(command) {
		if result, ok := inspectCommandFields(fields, goos); ok {
			return result
		}
	}

	return InteractiveCommandResult{}
}

func inspectCommandFields(fields []string, goos string) (InteractiveCommandResult, bool) {
	body := strings.ToLower(commandBody(fields))
	for _, seg := range interactiveSegments {
		if body == seg.match || strings.HasPrefix(body, seg.match+" ") {
			suggestion := seg.suggestion
			if goos == "windows" && seg.windowsSuggestion != "" {
				suggestion = seg.windowsSuggestion
			}
			return InteractiveCommandResult{Interactive: true, Command: seg.command, Reason: seg.reason, Suggestion: suggestion}, true
		}
	}
	first := firstProgram(fields)
	if first == "" {
		return InteractiveCommandResult{}, false
	}
	if payload := shellDashCPayload(first, fields); payload != "" {
		if inner := DetectInteractiveCommand(payload, goos); inner.Interactive {
			return inner, true
		}
		return InteractiveCommandResult{}, false
	}
	program, ok := interactivePrograms[first]
	if !ok || (program.windowsOnly && goos != "windows") {
		return InteractiveCommandResult{}, false
	}
	if hasNonInteractiveFlag(first, fields) {
		return InteractiveCommandResult{}, false
	}
	suggestion := program.suggestion
	if goos == "windows" && program.windowsSuggestion != "" {
		suggestion = program.windowsSuggestion
	}
	return InteractiveCommandResult{Interactive: true, Command: first, Reason: program.reason, Suggestion: suggestion}, true
}

var wrapperPrograms = map[string]bool{
	"sudo": true, "command": true, "env": true, "nohup": true, "time": true,
	"exec": true, "doas": true, "nice": true, "timeout": true, "stdbuf": true,
	"setsid": true, "ionice": true, "xargs": true,
}

var wrapperValueOptionsByProg = map[string]map[string]bool{
	"sudo":    {"-u": true, "--user": true, "-g": true, "--group": true, "-p": true, "--prompt": true, "-C": true, "--close-from": true, "-r": true, "--role": true, "-T": true, "--command-timeout": true, "-U": true, "--other-user": true, "-h": true, "--host": true, "-D": true, "--chdir": true, "-R": true, "--chroot": true},
	"doas":    {"-u": true, "-C": true},
	"env":     {"-u": true, "--unset": true, "-S": true, "--split-string": true, "-C": true, "--chdir": true},
	"timeout": {"-s": true, "--signal": true, "-k": true, "--kill-after": true},
	"nice":    {"-n": true, "--adjustment": true},
	"ionice":  {"-c": true, "--class": true, "-n": true, "--classdata": true, "-p": true, "--pid": true},
	"stdbuf":  {"-i": true, "--input": true, "-o": true, "--output": true, "-e": true, "--error": true},
	"xargs":   {"-a": true, "--arg-file": true, "-d": true, "--delimiter": true, "-E": true, "-I": true, "--replace": true, "-L": true, "--max-lines": true, "-n": true, "--max-args": true, "-P": true, "--max-procs": true, "-s": true, "--max-chars": true},
}

func wrapperConsumesValue(wrapper, option string) bool {
	if strings.Contains(option, "=") {
		return false
	}
	opts, ok := wrapperValueOptionsByProg[wrapper]
	return ok && opts[option]
}

func firstProgram(fields []string) string {
	wrapper := ""
	for index := 0; index < len(fields); index++ {
		field := fields[index]
		if strings.Contains(field, "=") && !strings.HasPrefix(field, "=") {
			continue
		}
		if strings.HasPrefix(field, "-") {
			if wrapperConsumesValue(wrapper, field) && index+1 < len(fields) {
				index++
			}
			continue
		}
		if isNumericToken(field) {
			continue
		}
		token := normalizeProgramToken(field)
		if wrapperPrograms[token] {
			wrapper = token
			continue
		}
		return token
	}
	return ""
}

func commandBody(fields []string) string {
	wrapper := ""
	for index := 0; index < len(fields); index++ {
		field := fields[index]
		if strings.Contains(field, "=") && !strings.HasPrefix(field, "=") {
			continue
		}
		if strings.HasPrefix(field, "-") {
			if wrapperConsumesValue(wrapper, field) && index+1 < len(fields) {
				index++
			}
			continue
		}
		if isNumericToken(field) {
			continue
		}
		if token := normalizeProgramToken(field); wrapperPrograms[token] {
			wrapper = token
			continue
		}
		return strings.Join(fields[index:], " ")
	}
	return ""
}

func isNumericToken(field string) bool {
	if field == "" {
		return false
	}
	for _, r := range field {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func shellDashCPayload(program string, fields []string) string {
	switch program {
	case "sh", "bash", "zsh", "ksh", "dash":
	default:
		return ""
	}
	start := programIndex(program, fields)
	if start < 0 {
		return ""
	}
	args := fields[start+1:]
	for i, arg := range args {
		if arg == "-c" || arg == "--command" {
			if i+1 < len(args) {
				return strings.Join(args[i+1:], " ")
			}
			return ""
		}
	}
	return ""
}

func normalizeProgramToken(field string) string {
	token := strings.TrimSpace(field)
	token = strings.TrimLeft(token, "$(")
	token = strings.TrimRight(token, ")")
	pathToken := stripChars(token, "\"'`")
	if windowsPathBasename, ok := windowsExecutablePathBasename(pathToken); ok {
		token = windowsPathBasename
	} else {
		token = stripChars(token, "\"'`\\")
		if i := strings.LastIndex(token, "/"); i >= 0 {
			token = token[i+1:]
		}
	}
	token = strings.ToLower(token)
	for _, suffix := range []string{".exe", ".cmd", ".bat", ".com"} {
		if strings.HasSuffix(token, suffix) {
			return strings.TrimSuffix(token, suffix)
		}
	}
	return token
}

func windowsExecutablePathBasename(token string) (string, bool) {
	drivePath := len(token) >= 3 &&
		((token[0] >= 'a' && token[0] <= 'z') || (token[0] >= 'A' && token[0] <= 'Z')) &&
		token[1] == ':'
	uncPath := strings.HasPrefix(token, `\\`)
	explicitRelativePath := strings.HasPrefix(token, `.\`) || strings.HasPrefix(token, `..\`)
	backslashRelativePath := strings.ContainsRune(token, '\\') && hasWindowsExecutableSuffix(token)
	if !drivePath && !uncPath && !explicitRelativePath && !backslashRelativePath {
		return "", false
	}
	index := strings.LastIndexAny(token, `\/`)
	if index >= 0 {
		if index+1 >= len(token) {
			return "", false
		}
		return token[index+1:], true
	}
	if drivePath && len(token) > 2 {
		return token[2:], true
	}
	return "", false
}

func hasWindowsExecutableSuffix(token string) bool {
	token = strings.ToLower(token)
	for _, suffix := range []string{".exe", ".cmd", ".bat", ".com"} {
		if strings.HasSuffix(token, suffix) {
			return true
		}
	}
	return false
}

func stripChars(s, cutset string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(cutset, r) {
			return -1
		}
		return r
	}, s)
}

func hasNonInteractiveFlag(program string, fields []string) bool {
	flags, isREPL := nonInteractiveREPLFlags[program]
	if !isREPL {
		return hasTrailingCommand(program, fields)
	}
	start := programIndex(program, fields)
	if start < 0 {
		return false
	}
	for _, arg := range fields[start+1:] {
		base := arg
		if i := strings.IndexByte(base, '='); i >= 0 {
			base = base[:i]
		}
		if infoExitFlags[base] {
			return true
		}
		for _, flag := range flags {
			if arg == flag || strings.HasPrefix(arg, flag+"=") {
				return true
			}
		}
		if !strings.HasPrefix(arg, "-") {
			return true
		}
	}
	return false
}

func hasTrailingCommand(program string, fields []string) bool {
	start := programIndex(program, fields)
	if start < 0 {
		return false
	}
	args := fields[start+1:]
	switch program {
	case "ssh":
		positional := 0
		for _, arg := range args {
			if !strings.HasPrefix(arg, "-") {
				positional++
			}
		}
		return positional >= 2
	case "sqlite3":
		positional := 0
		for _, arg := range args {
			if !strings.HasPrefix(arg, "-") {
				positional++
			}
		}
		return positional >= 2
	case "redis-cli":
		for _, arg := range args {
			if !strings.HasPrefix(arg, "-") {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func programIndex(program string, fields []string) int {
	for index, field := range fields {
		if normalizeProgramToken(field) == program {
			return index
		}
	}
	return -1
}

func splitShellSegments(command string) []string {
	segments := make([]string, 0)
	var current strings.Builder
	flush := func() {
		if seg := strings.TrimSpace(current.String()); seg != "" {
			segments = append(segments, seg)
		}
		current.Reset()
	}

	inSingle := false
	inDouble := false
	type substFrame struct {
		inSingle, inDouble bool
		backtick           bool
	}
	var substStack []substFrame
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		c := runes[i]

		if inSingle {
			current.WriteRune(c)
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if c == '\\' && i+1 < len(runes) {
			current.WriteRune(c)
			current.WriteRune(runes[i+1])
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = true
			current.WriteRune(c)
			continue
		}
		if c == '"' {
			inDouble = !inDouble
			current.WriteRune(c)
			continue
		}

		switch {
		case c == '`':
			if n := len(substStack); n > 0 && substStack[n-1].backtick {
				prev := substStack[n-1]
				substStack = substStack[:n-1]
				inSingle, inDouble = prev.inSingle, prev.inDouble
				flush()
				continue
			}
			flush()
			substStack = append(substStack, substFrame{inSingle, inDouble, true})
			inSingle, inDouble = false, false
			continue
		case c == '$' && i+1 < len(runes) && runes[i+1] == '(':
			flush()
			substStack = append(substStack, substFrame{inSingle, inDouble, false})
			inSingle, inDouble = false, false
			i++
			continue
		case c == ')' && len(substStack) > 0 && !substStack[len(substStack)-1].backtick && !inSingle && !inDouble:
			prev := substStack[len(substStack)-1]
			substStack = substStack[:len(substStack)-1]
			inSingle, inDouble = prev.inSingle, prev.inDouble
			flush()
			continue
		}

		if !inDouble {
			switch {
			case c == ';' || c == '|':
				flush()
				continue
			case c == '&' && i+1 < len(runes) && runes[i+1] == '&':
				flush()
				i++
				continue
			}
		}

		current.WriteRune(c)
	}
	flush()
	return segments
}

func normalizeWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
