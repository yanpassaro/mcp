package sandbox

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	lua "github.com/Shopify/go-lua"
)

const (
	MAX_OUTPUT_BYTES      = 256 * 1024
	MAX_RESULT_BYTES      = 256 * 1024
	MAX_SCRIPT_CONCURRENT = 4
	DEFAULT_TIMEOUT       = 180 * time.Second
)

var maxTimeout = envTimeout()

var reMain = regexp.MustCompile(`(?m)\bfunction\s+main\s*\(`)

var scriptSlots = make(chan struct{}, MAX_SCRIPT_CONCURRENT)

func envTimeout() time.Duration {
	v := strings.TrimSpace(os.Getenv("SANDBOX_EXEC_TIMEOUT_SECONDS"))
	if v == "" {
		return DEFAULT_TIMEOUT
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return DEFAULT_TIMEOUT
	}
	if n <= 0 {
		return DEFAULT_TIMEOUT
	}
	return time.Duration(n) * time.Second
}

type RunRequest struct {
	Code    string
	Args    string
	Timeout time.Duration
	Sink    func(string)
}

type RunResult struct {
	Name         string
	Description  string
	Data         string
	DataJSON     bool
	DataMarkdown bool
	Output       string
	Ok           bool
	Error        string
	Duration     time.Duration
	Truncated    bool
}

type luaResult struct {
	ok   bool
	msg  string
	data any
	md   bool
}

type runOutcome struct {
	res RunResult
	err error
}

func Run(store, tmp *Store, r RunRequest) (RunResult, error) {
	secrets := LoadSecrets()

	if r.Sink != nil {
		sink := r.Sink
		r.Sink = func(s string) { sink(secrets.Redact(s)) }
	}

	select {
	case scriptSlots <- struct{}{}:
	default:
		return RunResult{}, fmt.Errorf("limite de %d scripts simultâneos atingido; aguarde ou encerre os que travarem", MAX_SCRIPT_CONCURRENT)
	}

	ch := make(chan runOutcome, 1)
	go func() {
		defer func() { <-scriptSlots }()
		res, err := execScript(store, tmp, r, secrets)
		ch <- runOutcome{res, err}
	}()

	timeout := r.Timeout
	if timeout <= 0 {
		timeout = maxTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}

	select {
	case o := <-ch:
		o.res.Output = secrets.Redact(o.res.Output)
		o.res.Data = secrets.Redact(o.res.Data)
		o.res.Error = secrets.Redact(o.res.Error)
		o.res.Description = secrets.Redact(o.res.Description)
		if o.err != nil {
			return o.res, fmt.Errorf("%s", secrets.Redact(o.err.Error()))
		}
		return o.res, nil
	case <-time.After(timeout):
		return RunResult{
			Error:    fmt.Sprintf("tempo de execução excedido (%s)", timeout),
			Duration: timeout,
			Ok:       false,
		}, nil
	}
}

func execScript(store, tmp *Store, r RunRequest, secrets *Secrets) (RunResult, error) {
	code := strings.TrimSpace(r.Code)
	if code == "" {
		return RunResult{}, fmt.Errorf("código vazio: informe 'code'")
	}
	code = ensureMain(code)

	name, desc := parseMeta(code)

	reg := newSQLRegistry()
	defer reg.close()

	L := lua.NewState()
	lua.Require(L, "base", lua.BaseOpen, true)
	lua.Require(L, "table", lua.TableOpen, true)
	lua.Require(L, "string", lua.StringOpen, true)
	lua.Require(L, "math", lua.MathOpen, true)
	hardenLua(L)

	outBuf := strings.Builder{}
	truncated := false
	writeOut := func(s string) {
		if outBuf.Len() >= MAX_OUTPUT_BYTES {
			truncated = true
			return
		}
		remaining := MAX_OUTPUT_BYTES - outBuf.Len()
		if len(s) > remaining {
			s = s[:remaining]
			truncated = true
		}
		outBuf.WriteString(s)
		if r.Sink != nil {
			r.Sink(s)
		}
	}

	res := (*luaResult)(nil)
	buildStd(L, store, tmp, reg, r.Args, writeOut, &res, secrets)
	L.SetGlobal("std")

	L.PushGoFunction(func(l *lua.State) int {
		parts := make([]string, 0, l.Top())
		for i := 1; i <= l.Top(); i++ {
			parts = append(parts, argString(l, i))
		}
		writeOut(fmt.Sprintf("%s\n", strings.Join(parts, " ")))
		return 0
	})
	L.SetGlobal("print")

	start := time.Now()
	if err := L.Load(strings.NewReader(code), "@script", "t"); err != nil {
		return RunResult{Name: name, Description: desc, Output: outBuf.String(), Duration: time.Since(start), Ok: false, Error: callError(L, err)}, nil
	}
	if err := L.ProtectedCall(0, 0, 0); err != nil {
		return RunResult{Name: name, Description: desc, Output: outBuf.String(), Duration: time.Since(start), Ok: false, Error: callError(L, err)}, nil
	}

	result := RunResult{Name: name, Description: desc, Output: outBuf.String(), Ok: true, Truncated: truncated}

	L.Global("main")
	if L.IsNil(L.Top()) {
		result.Ok = false
		result.Error = "o script precisa definir `function main(std)`"
		result.Duration = time.Since(start)
		return result, nil
	}
	L.Global("std")
	if err := L.ProtectedCall(1, 1, 0); err != nil {
		result.Ok = false
		result.Error = callError(L, err)
		result.Output = outBuf.String()
		result.Duration = time.Since(start)
		return result, nil
	}
	ret := L.Top()
	result.Duration = time.Since(start)
	result.Output = outBuf.String()

	if res == nil {
		if !L.IsNil(ret) {
			result.Data, result.DataJSON = renderData(secrets.RedactValue(luaToAny(L, ret)))
		}
	}
	if res != nil {
		result.Ok = res.ok
		if !res.ok {
			result.Error = res.msg
		}
		if res.md {
			if res.ok {
				if s, ok := res.data.(string); ok {
					result.Data, result.DataMarkdown = s, true
				}
			}
		}
		if !res.md {
			if res.ok {
				result.Data, result.DataJSON = renderData(secrets.RedactValue(res.data))
			}
		}
	}
	if len(result.Data) > MAX_RESULT_BYTES {
		result.Data = fmt.Sprintf("%s\n... (truncado)", safeTruncate(result.Data, MAX_RESULT_BYTES))
		result.Truncated = true
	}
	return result, nil
}

func safeTruncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	end := max
	for end > 0 {
		if utf8.RuneStart(s[end]) {
			break
		}
		end--
	}
	return s[:end]
}

func hardenLua(l *lua.State) {
	for _, name := range []string{
		"dofile", "loadfile", "load", "loadstring", "require", "module",
		"collectgarbage", "gcinfo", "getfenv", "setfenv", "newproxy",
		"os", "io", "debug", "package", "coroutine", "cjson",
	} {
		l.PushNil()
		l.SetGlobal(name)
	}
}

func callError(l *lua.State, err error) string {
	msg := ""
	if l.Top() > 0 {
		s, ok := l.ToString(l.Top())
		if ok {
			if s != "" {
				msg = s
			}
		}
	}
	if msg == "" {
		msg = errorText(err)
	}
	msg = strings.TrimPrefix(msg, "runtime error: ")
	msg = strings.TrimPrefix(msg, "error: ")
	return msg
}

func ParseMeta(code string) (name, desc string) {
	return parseMeta(code)
}

func parseMeta(code string) (string, string) {
	name, desc := "", ""
	for _, line := range strings.Split(code, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "--") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "--"))
		if strings.HasPrefix(line, "name=") {
			name = strings.Trim(strings.TrimPrefix(line, "name="), `"' `)
			continue
		}
		if strings.HasPrefix(line, "desc=") {
			desc = strings.Trim(strings.TrimPrefix(line, "desc="), `"' `)
		}
	}
	return name, desc
}

func ensureMain(code string) string {
	if reMain.MatchString(code) {
		return code
	}
	return "function main(std)\n" + code + "\nend\n"
}

func buildStd(L *lua.State, store, tmp *Store, reg *sqlRegistry, args string, writeOut func(string), res **luaResult, secrets *Secrets) {
	L.NewTable()
	std := L.Top()

	buildLog(L, writeOut)
	L.SetField(std, "log")

	buildResult(L, res)
	L.SetField(std, "result")

	pushAny(L, parseArgs(args))
	L.SetField(std, "args")

	setModule := func(name string, build func() int) {
		build()
		L.SetField(std, name)
	}
	setModule("io", func() int { return buildIO(L, store) })
	setModule("tmp", func() int { return buildTmp(L, tmp) })
	setModule("date", func() int { return buildDate(L) })
	setModule("random", func() int { return buildRandom(L) })
	setModule("str", func() int { return buildStr(L) })
	setModule("list", func() int { return buildList(L) })
	setModule("num", func() int { return buildNum(L) })
	setModule("encode", func() int { return buildEncode(L) })
	setModule("json", func() int { return buildJson(L) })
	setModule("assert", func() int { return buildAssert(L) })
	setModule("net", func() int { return buildNet(L, store) })
	setModule("secrets", func() int { return buildSecrets(L, secrets) })
	setModule("sql", func() int { return buildSQL(L, reg, store, tmp) })
	setModule("csv", func() int { return buildCSV(L) })
	setModule("xml", func() int { return buildXML(L) })
	setModule("excel", func() int { return buildExcel(L, store, tmp) })
	setModule("image", func() int { return buildImage(L, store, tmp) })
	setModule("data", func() int { return buildData(L, reg, store, tmp) })
	setModule("regex", func() int { return buildRegex(L) })
	setModule("template", func() int { return buildTemplate(L) })
	setModule("human", func() int { return buildHuman(L) })
	setModule("schema", func() int { return buildSchema(L) })
	setModule("diff", func() int { return buildDiff(L) })
	setModule("pipe", func() int { return buildPipe(L) })
	setModule("unit", func() int { return buildUnit(L) })
}

func buildLog(L *lua.State, writeOut func(string)) int {
	t := newTable(L)
	print := func(l *lua.State) int {
		parts := make([]string, 0, l.Top())
		for i := 1; i <= l.Top(); i++ {
			parts = append(parts, argString(l, i))
		}
		writeOut(strings.Join(parts, " ") + "\n")
		return 0
	}
	setGoFunc(L, t, "ok", print)
	setGoFunc(L, t, "err", print)
	setGoFunc(L, t, "log", print)
	setGoFunc(L, t, "error", print)
	setGoFunc(L, t, "info", print)
	setGoFunc(L, t, "warn", print)
	return t
}

func buildResult(L *lua.State, res **luaResult) int {
	t := newTable(L)
	setGoFunc(L, t, "ok", func(l *lua.State) int {
		*res = &luaResult{ok: true, data: luaToAny(l, 1)}
		return 0
	})
	setGoFunc(L, t, "render", func(l *lua.State) int {
		*res = &luaResult{ok: true, data: renderTemplate(argString(l, 1), toAnyMap(l, 2)), md: true}
		return 0
	})
	setGoFunc(L, t, "err", func(l *lua.State) int {
		*res = &luaResult{ok: false, msg: argString(l, 1)}
		return 0
	})
	return t
}
