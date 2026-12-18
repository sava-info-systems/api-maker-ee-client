package apimaker

// G is `g` in the app : `g.Sys` of the code of API Maker (custom APIs, hooks, schedulers), called from the app's own
// process. The same calls, with the same structs and the same answers as in a custom API written in Go : code moves
// between a custom API and the app as it is.
//
//	g := apimaker.NewG(apimaker.GOptions{})
//	notes, err := g.Sys.Db.Gen.GetAllGen(am.GetAll{Instance: "supabase", Database: "postgres", Collection: "public.notes", Limit: 10})
//
// Each call is made by the engine for the project's account, as its code makes it, so g belongs to code which runs on a
// server. Nothing is reached until the first call, which finds the engine : with a local URL, or none, the engine of
// ./api_maker runs inside this process (OpenEngine) and each call is a call of its library, never HTTP, with no key ;
// GOptions.URL and GOptions.Key (or SUPABASE_URL, and SUPABASE_SECRET_KEY or SUPABASE_SERVICE_ROLE_KEY) name an engine
// of another machine, reached over HTTP (`POST <engine>/am/v1/sys/<call>`, the arguments as a list of JSON :
// clients/spec/README.md). A call which fails gives an *am.Errors. The package am is the one the runner of Go of the
// engine gives code, copied by clients/g_library.py.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/sava-info-systems/api-maker-ee-client/v4/am"
)

// sysPath is where the calls are made, on the engine.
const sysPath = "/am/v1/sys/"

// GOptions say where g finds its engine, when the defaults do not fit.
type GOptions struct {
	// URL is the engine's URL (default SUPABASE_URL). A URL of another machine is reached over HTTP ; a local one, or
	// none, runs the engine of the api_maker folder inside this process (no HTTP, no key).
	URL string
	// Key is the project's secret key for an engine reached by its URL, sb_secret_… or the service_role key (default
	// SUPABASE_SECRET_KEY, else SUPABASE_SERVICE_ROLE_KEY).
	Key string
	// Engine is "auto" (the default), "local" (always the folder's), "remote" (URL only) or "off" (no g).
	Engine string
	// Project is the api_maker folder (default ./api_maker, or API_MAKER_PROJECT).
	Project string
	// Cwd is the folder Project is read from (default the current folder).
	Cwd string
	// Headers are sent with every call (a proxy's own).
	Headers map[string]string
	// Client is the HTTP client the calls to an engine of another machine go through (default http.DefaultClient).
	Client *http.Client
	// Listen opens the ports of the project too (its APIs for browsers, the admin panel), when its engine runs in this
	// process : one process of a machine may.
	Listen bool
}

// G is g of the app : what the code of API Maker gets, but the request and the answer, which the app has its own of.
type G struct {
	// Sys holds the calls of the code of API Maker : Sys.Db (and Sys.Db.Gen, Sys.Db.Full), Sys.System, Sys.Cache.
	Sys *am.Sys
	// Logger writes lines on the standard output, under the names of the logger of the code of API Maker.
	Logger *Logger
	wire   *wire
}

// EngineInfo is the engine the calls go to : InProcess when it is the engine of the folder inside this process (API is
// empty then).
type EngineInfo struct {
	API       string
	Attached  bool
	InProcess bool
}

// Logger is g.Logger of the app : the parts of a line, joined by spaces.
type Logger struct{}

func (Logger) write(parts []any) {
	written := make([]string, len(parts))
	for index, part := range parts {
		switch value := part.(type) {
		case string:
			written[index] = value
		case am.M, map[string]any, []any:
			text, err := am.Marshal(value)
			if err != nil {
				written[index] = fmt.Sprint(value)
			} else {
				written[index] = string(text)
			}
		default:
			written[index] = fmt.Sprint(value)
		}
	}
	fmt.Println(strings.Join(written, " "))
}

// Log writes a line.
func (l *Logger) Log(parts ...any) { l.write(parts) }

// Debug writes a line.
func (l *Logger) Debug(parts ...any) { l.write(parts) }

// Info writes a line.
func (l *Logger) Info(parts ...any) { l.write(parts) }

// Warn writes a line.
func (l *Logger) Warn(parts ...any) { l.write(parts) }

// Error writes a line.
func (l *Logger) Error(parts ...any) { l.write(parts) }

// NewG gives g for the app : nothing is reached until the first call.
func NewG(options GOptions) *G {
	w := &wire{options: options}
	run := &am.Run{Req: am.M{}, Res: am.M{}, Calls: w.call}
	made := am.NewG(run)
	return &G{Sys: made.Sys, Logger: &Logger{}, wire: w}
}

// Engine is the engine the calls go to, found at the first call.
func (g *G) Engine() (EngineInfo, error) {
	found, err := g.wire.engine()
	if err != nil {
		return EngineInfo{}, err
	}
	return EngineInfo{API: found.api, Attached: found.attached, InProcess: found.here != nil}, nil
}

type engineOf struct {
	api      string
	key      string
	attached bool
	// here is the engine of the folder inside this process.
	here *Engine
}

// wire carries the calls of one g : the engine found at the first call.
type wire struct {
	options GOptions
	lock    sync.Mutex
	found   *engineOf
}

func failure(code int, message string) error {
	return &am.Errors{List: []am.M{{"code": code, "message": message}}}
}

func (w *wire) engine() (*engineOf, error) {
	w.lock.Lock()
	defer w.lock.Unlock()
	if w.found != nil {
		return w.found, nil
	}
	found, err := findEngine(w.options)
	if err != nil {
		return nil, err
	}
	w.found = found
	return found, nil
}

// findEngine decides where the calls go : the decisions of LocalFolder, and API_MAKER=off, which has no g.
func findEngine(options GOptions) (*engineOf, error) {
	mode := options.Engine
	if mode == "" {
		mode = "auto"
	}
	switch mode {
	case "auto", "local", "remote", "off":
	default:
		return nil, failure(500, fmt.Sprintf("GOptions.Engine is \"auto\", \"local\", \"remote\" or \"off\" : not %q", mode))
	}
	if os.Getenv("API_MAKER") == "off" || mode == "off" {
		return nil, failure(503, "API_MAKER=off : the app runs on Supabase, which has no g. g calls the API Maker engine.")
	}
	address := options.URL
	if address == "" {
		address = os.Getenv("SUPABASE_URL")
	}
	key := options.Key
	if key == "" {
		key = os.Getenv("SUPABASE_SECRET_KEY")
	}
	if key == "" {
		key = os.Getenv("SUPABASE_SERVICE_ROLE_KEY")
	}
	if mode == "local" || (mode == "auto" && (address == "" || IsLocal(address))) {
		if folder := ProjectFolder(options.Project, options.Cwd); folder != "" {
			engine, err := OpenEngine(folder, EngineOptions{Listen: options.Listen})
			if err != nil {
				return nil, failure(503, err.Error())
			}
			return &engineOf{attached: true, here: engine}, nil
		}
		if mode == "local" {
			cwd := options.Cwd
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			return nil, failure(500, "No api_maker folder with a config.toml in "+cwd+" : `npx api-maker init` makes one.")
		}
	}
	if address == "" {
		return nil, failure(500, "No engine for g : run it next to an api_maker folder, or give GOptions.URL and GOptions.Key (or SUPABASE_URL and SUPABASE_SECRET_KEY).")
	}
	if key == "" {
		return nil, failure(401, "No secret key for g : give GOptions.Key (or SUPABASE_SECRET_KEY, SUPABASE_SERVICE_ROLE_KEY). g makes the calls of the project's code, the secret key opens them.")
	}
	return &engineOf{api: strings.TrimRight(address, "/"), key: key, attached: false}, nil
}

func (w *wire) client() *http.Client {
	if w.options.Client != nil {
		return w.options.Client
	}
	return http.DefaultClient
}

// send posts a call to an engine of another machine.
func (w *wire) send(found *engineOf, api string, body []byte) (*http.Response, error) {
	request, err := http.NewRequest(http.MethodPost, found.api+sysPath+api, bytes.NewReader(body))
	if err != nil {
		return nil, failure(500, err.Error())
	}
	for name, value := range w.options.Headers {
		request.Header.Set(name, value)
	}
	request.Header.Set("apikey", found.key)
	request.Header.Set("content-type", "application/json")
	answer, err := w.client().Do(request)
	if err != nil {
		return nil, failure(503, fmt.Sprintf("The engine at %s did not answer : %v", found.api, err))
	}
	return answer, nil
}

// saidHere reads what the engine of this process answered a call, as answerOf does.
func saidHere(answer *Answer) (am.M, error) {
	said, err := am.Parse(answer.Body)
	if message, ok := said.(am.M); err == nil && ok {
		if _, ok := message["ok"].(bool); ok {
			return message, nil
		}
	}
	status := answer.Status
	if status < 400 {
		status = 502
	}
	return am.M{"ok": false, "errors": []any{am.M{"code": float64(status), "message": fmt.Sprintf("The engine answered %d : %s", answer.Status, limited(answer.Body))}}}, nil
}

// answerOf reads what the engine answered a call : `{"ok": …, "value": …}` or `{"ok": false, "errors": […]}`, as a
// runner is answered.
func answerOf(answer *http.Response, found *engineOf) (am.M, error) {
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		return nil, failure(503, fmt.Sprintf("The engine at %s broke off its answer : %v", found.api, err))
	}
	said, err := am.Parse(text)
	if message, ok := said.(am.M); err == nil && ok {
		if _, ok := message["ok"].(bool); ok {
			return message, nil
		}
	}
	status := answer.StatusCode
	why := fmt.Sprintf("The engine at %s answered HTTP %d : %s", found.api, status, limited(text))
	if status == http.StatusNotFound {
		why = fmt.Sprintf("The engine at %s does not answer the calls of g (HTTP 404) : it needs API Maker 4.7 or newer, in project mode.", found.api)
	}
	if status < 400 {
		status = 502
	}
	return am.M{"ok": false, "errors": []any{am.M{"code": float64(status), "message": why}}}, nil
}

func limited(text []byte) string {
	if len(text) > 200 {
		return string(text[:200])
	}
	return string(text)
}

// isStream says whether a call hands its rows over as they arrive.
func isStream(api string) bool {
	return strings.HasSuffix(api, "ByStream") || strings.HasSuffix(api, "ByStreamGen")
}

// call is how the calls of g's run go to the engine (am.Run.Calls).
func (w *wire) call(api string, args []any) (am.M, error) {
	if isStream(api) && len(args) == 2 {
		return w.stream(api, args)
	}
	body, err := am.Marshal(args)
	if err != nil {
		return nil, err
	}
	found, err := w.engine()
	if err != nil {
		return nil, err
	}
	if found.here != nil {
		answer, err := found.here.Sys(context.Background(), api, body)
		if err != nil {
			return nil, failure(503, err.Error())
		}
		return saidHere(answer)
	}
	answer, err := w.send(found, api, body)
	if err != nil {
		return nil, err
	}
	return answerOf(answer, found)
}

// stream sends a call which hands its rows over as they arrive : the function stays here (`$rows` names it), each
// line of rows goes to it (am.TakeRows), and the last line says how the call ended.
func (w *wire) stream(api string, args []any) (am.M, error) {
	to, ok := numberOf(am.AsM(args[1])["$rows"])
	if !ok {
		return nil, failure(400, "g.Sys."+api+" takes a query and a function which gets each row")
	}
	body, err := am.Marshal([]any{args[0]})
	if err != nil {
		return nil, err
	}
	found, err := w.engine()
	if err != nil {
		return nil, err
	}
	if found.here != nil {
		return streamHere(found.here, api, body, to)
	}
	answer, err := w.send(found, api, body)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(answer.Header.Get("content-type"), "ndjson") {
		return answerOf(answer, found)
	}
	defer answer.Body.Close()
	lines := bufio.NewReader(answer.Body)
	for {
		line, err := lines.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			said, parseErr := am.Parse(line)
			if parseErr != nil {
				return nil, failure(502, fmt.Sprintf("The engine at %s sent a line which is no JSON : %v", found.api, parseErr))
			}
			message := am.AsM(said)
			if done, ok := message["done"]; ok {
				return am.AsM(done), nil
			}
			rows, _ := message["rows"].([]any)
			// What the function returns as an error ends the call : the rest of the answer is not read.
			if takeErr := am.TakeRows(to, rows); takeErr != nil {
				return nil, takeErr
			}
		}
		if err != nil {
			return nil, failure(502, fmt.Sprintf("The engine at %s stopped before the end of the rows of %s.", found.api, api))
		}
	}
}

// streamHere is a call of the engine of this process which hands its rows over : its lines taken one at a time.
func streamHere(engine *Engine, api string, body []byte, to int64) (am.M, error) {
	ctx := context.Background()
	answer, err := engine.Sys(ctx, api, body)
	if err != nil {
		return nil, failure(503, err.Error())
	}
	if !answer.Streamed {
		return saidHere(answer)
	}
	for {
		kind, line, err := engine.Next(ctx, answer.Stream)
		if err != nil || kind != PieceData {
			engine.Drop(answer.Stream)
			return nil, failure(502, fmt.Sprintf("The engine stopped before the end of the rows of %s.", api))
		}
		said, parseErr := am.Parse(line)
		if parseErr != nil {
			engine.Drop(answer.Stream)
			return nil, failure(502, fmt.Sprintf("The engine sent a line which is no JSON : %v", parseErr))
		}
		message := am.AsM(said)
		if done, ok := message["done"]; ok {
			engine.Drop(answer.Stream)
			return am.AsM(done), nil
		}
		rows, _ := message["rows"].([]any)
		// What the function returns as an error ends the call : the engine stops reading the rows.
		if takeErr := am.TakeRows(to, rows); takeErr != nil {
			engine.Drop(answer.Stream)
			return nil, takeErr
		}
	}
}

func numberOf(value any) (int64, bool) {
	switch number := value.(type) {
	case int64:
		return number, true
	case int:
		return int64(number), true
	case float64:
		return int64(number), true
	}
	return 0, false
}
