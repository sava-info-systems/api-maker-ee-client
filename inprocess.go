package apimaker

// What the engine of the app's project folder in this process is, whatever builds it (library.go with cgo,
// library_nocgo.go without) : how its requests and answers are written, where its library is found, and the
// http.RoundTripper which gives the app's Supabase client the engine without the network.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// The kinds of the pieces of a stream or of a socket (Engine.Next).
const (
	// PieceEnd : no more pieces, the stream ended, the socket closed.
	PieceEnd byte = 0
	// PieceData : bytes of a body, a line of a call of g, a message of text of a socket.
	PieceData byte = 1
	// PieceBinary : a message of bytes of a socket.
	PieceBinary byte = 2
	// PieceFailed : the stream failed, the bytes say why.
	PieceFailed byte = 3
)

// streamedFlag : the body of an answer comes in pieces, from the stream it names.
const streamedFlag = 1

// EngineOptions say how the engine of a folder runs in this process.
type EngineOptions struct {
	// Listen opens the ports of the project too (its APIs for browsers, the admin panel) : one process of a machine may.
	Listen bool
	// Log is where the engine writes what it says : "file" (api_maker/.run/app.log, the default), "stderr" or "off".
	Log string
}

// Engine is the engine of a project folder in this process (OpenEngine gives it). It is an http.RoundTripper : the
// requests of an http.Client whose Transport it is go to the engine, whatever their address.
type Engine struct {
	id     uint64
	folder string
	listen bool
}

// Folder is the project folder of the engine.
func (e *Engine) Folder() string { return e.folder }

// Answer is an answer of the engine : its status, its headers, its body ; the stream its body comes from when
// Streamed.
type Answer struct {
	Status   int
	Headers  [][2]string
	Streamed bool
	Stream   uint64
	Body     []byte
}

// Header gives the value of a header : the first of that name, case aside.
func (a *Answer) Header(name string) string {
	for _, header := range a.Headers {
		if strings.EqualFold(header[0], name) {
			return header[1]
		}
	}
	return ""
}

// writeHead writes the head of a request as the library reads it : the method, the target, the headers, lengths
// little-endian.
func writeHead(method, target string, headers [][2]string) []byte {
	size := 12 + len(method) + len(target)
	for _, header := range headers {
		size += 8 + len(header[0]) + len(header[1])
	}
	head := make([]byte, 0, size)
	text := func(value string) {
		head = binary.LittleEndian.AppendUint32(head, uint32(len(value)))
		head = append(head, value...)
	}
	text(method)
	text(target)
	head = binary.LittleEndian.AppendUint32(head, uint32(len(headers)))
	for _, header := range headers {
		text(header[0])
		text(header[1])
	}
	return head
}

// errCutShort says an answer of the library is cut short : it never is, unless the library and the client differ.
var errCutShort = errors.New("an answer of the API Maker engine library is cut short")

// readAnswer reads an answer as the library writes it.
func readAnswer(data []byte) (*Answer, error) {
	if len(data) < 8 {
		return nil, errCutShort
	}
	answer := &Answer{Status: int(binary.LittleEndian.Uint16(data[0:2]))}
	flags := binary.LittleEndian.Uint16(data[2:4])
	count := int(binary.LittleEndian.Uint32(data[4:8]))
	at := 8
	text := func() (string, bool) {
		if len(data) < at+4 {
			return "", false
		}
		length := int(binary.LittleEndian.Uint32(data[at : at+4]))
		if len(data) < at+4+length {
			return "", false
		}
		value := string(data[at+4 : at+4+length])
		at += 4 + length
		return value, true
	}
	answer.Headers = make([][2]string, 0, count)
	for range count {
		name, ok := text()
		if !ok {
			return nil, errCutShort
		}
		value, ok := text()
		if !ok {
			return nil, errCutShort
		}
		answer.Headers = append(answer.Headers, [2]string{name, value})
	}
	if flags&streamedFlag != 0 {
		if len(data) < at+8 {
			return nil, errCutShort
		}
		answer.Streamed = true
		answer.Stream = binary.LittleEndian.Uint64(data[at : at+8])
		at += 8
	}
	answer.Body = data[at:]
	return answer, nil
}

func marshalJSON(value any) ([]byte, error) { return json.Marshal(value) }

func unmarshalJSON(data []byte, into any) error { return json.Unmarshal(data, into) }

// LibraryFile is the file of the library of the engine on this system.
func LibraryFile() string {
	switch runtime.GOOS {
	case "windows":
		return "am_engine.dll"
	case "darwin":
		return "libam_engine.dylib"
	}
	return "libam_engine.so"
}

// npmPlatform is this machine as npm names the packages of the engine : darwin-arm64, linux-x64, win32-x64.
func npmPlatform() string {
	system := runtime.GOOS
	if system == "windows" {
		system = "win32"
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	return system + "-" + arch
}

// LibraryPath finds the library of the engine : AM_ENGINE_LIBRARY, else next to AM_ENGINE_PATH, next to api_maker_be
// on the PATH, or in the npm package of the engine for this machine (node_modules/<engine package>-<platform>-<arch>,
// looked for from `cwd` up).
func LibraryPath(cwd string) (string, error) {
	if named := os.Getenv("AM_ENGINE_LIBRARY"); named != "" {
		absolute, err := filepath.Abs(named)
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(absolute); err != nil || info.IsDir() {
			return "", fmt.Errorf("AM_ENGINE_LIBRARY names %s, which is not there : the file of the API Maker engine library (%s)", absolute, LibraryFile())
		}
		return absolute, nil
	}
	var places []string
	if program := os.Getenv("AM_ENGINE_PATH"); program != "" {
		if absolute, err := filepath.Abs(program); err == nil {
			places = append(places, filepath.Join(filepath.Dir(absolute), LibraryFile()))
		}
	}
	if program, err := execLookPath("api_maker_be"); err == nil {
		places = append(places, filepath.Join(filepath.Dir(program), LibraryFile()))
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if absolute, err := filepath.Abs(cwd); err == nil {
		packaged := filepath.FromSlash(enginePackage + "-" + npmPlatform())
		for folder := absolute; ; folder = filepath.Dir(folder) {
			places = append(places, filepath.Join(folder, "node_modules", packaged, LibraryFile()))
			if filepath.Dir(folder) == folder {
				break
			}
		}
	}
	for _, place := range places {
		if info, err := os.Stat(place); err == nil && !info.IsDir() {
			return place, nil
		}
	}
	return "", fmt.Errorf("the API Maker engine library (%s) is not found : npm install %s in the app's folder (or set AM_ENGINE_LIBRARY to the file of the library)", LibraryFile(), enginePackage)
}

// execLookPath finds a program on the PATH.
var execLookPath = exec.LookPath

// leftOut are headers of a network which the engine in this process has not : it compresses nothing for it.
var leftOut = map[string]bool{"Accept-Encoding": true, "Connection": true, "Keep-Alive": true, "Transfer-Encoding": true, "Upgrade": true}

// RoundTrip sends a request of an http.Client to the engine : the address of its URL is not looked at, its path and
// query are the engine's.
func (e *Engine) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		read, err := io.ReadAll(request.Body)
		request.Body.Close()
		if err != nil {
			return nil, err
		}
		body = read
	}
	headers := make([][2]string, 0, len(request.Header)+1)
	for name, values := range request.Header {
		if leftOut[http.CanonicalHeaderKey(name)] {
			continue
		}
		for _, value := range values {
			headers = append(headers, [2]string{name, value})
		}
	}
	answer, err := e.Fetch(request.Context(), request.Method, request.URL.RequestURI(), headers, body)
	if err != nil {
		return nil, err
	}
	response := &http.Response{
		Status:     strconv.Itoa(answer.Status) + " " + http.StatusText(answer.Status),
		StatusCode: answer.Status,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
		Request:    request,
	}
	for _, header := range answer.Headers {
		if http.CanonicalHeaderKey(header[0]) == "Content-Length" {
			continue
		}
		response.Header.Add(header[0], header[1])
	}
	if answer.Streamed {
		response.ContentLength = -1
		response.Body = &pieces{engine: e, stream: answer.Stream, ctx: request.Context()}
	} else {
		response.ContentLength = int64(len(answer.Body))
		response.Body = io.NopCloser(bytes.NewReader(answer.Body))
	}
	return response, nil
}

// Client is an *http.Client whose requests go to the engine in this process.
func (e *Engine) Client() *http.Client {
	return &http.Client{Transport: e}
}

// pieces is a body which comes in pieces : each one asked of the engine when it is read.
type pieces struct {
	engine *Engine
	stream uint64
	ctx    context.Context
	kept   []byte
	ended  bool
}

func (p *pieces) Read(into []byte) (int, error) {
	for len(p.kept) == 0 {
		if p.ended {
			return 0, io.EOF
		}
		kind, data, err := p.engine.Next(p.ctx, p.stream)
		if err != nil {
			p.ended = true
			return 0, err
		}
		switch kind {
		case PieceData, PieceBinary:
			p.kept = data
		case PieceEnd:
			p.ended = true
			return 0, io.EOF
		default:
			p.ended = true
			return 0, errors.New(string(data))
		}
	}
	read := copy(into, p.kept)
	p.kept = p.kept[read:]
	return read, nil
}

func (p *pieces) Close() error {
	if !p.ended {
		p.ended = true
		p.engine.Drop(p.stream)
	}
	return nil
}

// LocalFolder says where the app's Supabase client goes : the api_maker folder whose engine runs in this process (a
// local URL, or Engine "local"), or "" when it goes to the URL (a URL of another machine, Engine "remote" or "off",
// API_MAKER=off, no api_maker folder). The rules are the ones of every client (clients/spec).
func LocalFolder(supabaseURL string, options Options) string {
	mode := options.Engine
	if mode == "" {
		mode = "auto"
	}
	if os.Getenv("API_MAKER") == "off" {
		mode = "off"
	}
	if mode == "off" || mode == "remote" {
		return ""
	}
	folder := ProjectFolder(options.Project, "")
	if folder == "" || (mode == "auto" && !IsLocal(supabaseURL)) {
		return ""
	}
	return folder
}

// HTTPClient gives the *http.Client the app's Supabase client is to send its requests with : for a local URL, one
// whose requests go to the engine of the folder in this process (no network) ; else http.DefaultClient, to the URL.
//
//	http, err := apimaker.HTTPClient(os.Getenv("SUPABASE_URL"), apimaker.Options{})
func HTTPClient(supabaseURL string, options Options) (*http.Client, error) {
	folder := LocalFolder(supabaseURL, options)
	if folder == "" {
		return http.DefaultClient, nil
	}
	engine, err := OpenEngine(folder, EngineOptions{Listen: options.Listen})
	if err != nil {
		return nil, err
	}
	return engine.Client(), nil
}
