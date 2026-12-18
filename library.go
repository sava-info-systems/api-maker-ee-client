//go:build cgo

package apimaker

// The engine of the app's project folder, inside this process : the library of the engine (libam_engine), loaded with
// dlopen and called through cgo, without the network. Every request of the app's Supabase client (Engine.RoundTrip),
// every call of g and every socket of Realtime of the local engine goes through here : no HTTP between the app and
// its engine.
//
// A call does not hold a thread of the system while the engine works : its answer comes into a queue of the library,
// which one goroutine takes from (on a thread of its own), handing each answer to the goroutine which waits for it.

/*
#cgo linux LDFLAGS: -ldl
#include <stdint.h>
#include <stdlib.h>
#ifdef _WIN32
#include <windows.h>
#else
#include <dlfcn.h>
#endif

typedef struct { uint8_t *ptr; size_t len; size_t cap; } AmBytes;
typedef void (*AmDone)(void *, uint64_t, const uint8_t *, size_t);

static uint32_t (*f_abi)(void);
static void (*f_free)(AmBytes);
static uint64_t (*f_open)(const uint8_t *, size_t, AmBytes *);
static int32_t (*f_wait)(uint64_t, uint32_t, AmBytes *);
static void (*f_close)(uint64_t, uint32_t);
static int32_t (*f_describe)(uint64_t, AmBytes *);
static int32_t (*f_fetch)(uint64_t, const uint8_t *, size_t, const uint8_t *, size_t, uint64_t, AmDone, void *, uint64_t);
static int32_t (*f_sys)(uint64_t, const uint8_t *, size_t, const uint8_t *, size_t, uint32_t, uint64_t, AmDone, void *, uint64_t);
static int32_t (*f_socket)(uint64_t, const uint8_t *, size_t, uint64_t, AmDone, void *, uint64_t);
static int32_t (*f_send)(uint64_t, uint32_t, const uint8_t *, size_t);
static int32_t (*f_next)(uint64_t, uint64_t, AmDone, void *, uint64_t);
static void (*f_drop)(uint64_t);
static uint64_t (*f_queue)(void);
static int32_t (*f_take)(uint64_t, uint32_t, uint64_t *, AmBytes *);

static void *am_symbol(void *library, const char *name) {
#ifdef _WIN32
	return (void *)GetProcAddress((HMODULE)library, name);
#else
	return dlsym(library, name);
#endif
}

// Loads the library and finds its functions : NULL, or why it could not.
static const char *am_load(const char *path) {
#ifdef _WIN32
	void *library = (void *)LoadLibraryA(path);
	if (!library) return "the library could not be loaded (LoadLibrary)";
#else
	void *library = dlopen(path, RTLD_NOW | RTLD_LOCAL);
	if (!library) return dlerror();
#endif
#define FIND(field, name) if (!(*(void **)(&field) = am_symbol(library, name))) return "the library has no " name;
	FIND(f_abi, "am_engine_abi")
	FIND(f_free, "am_engine_free")
	FIND(f_open, "am_engine_open")
	FIND(f_wait, "am_engine_wait")
	FIND(f_close, "am_engine_close")
	FIND(f_describe, "am_engine_describe")
	FIND(f_fetch, "am_engine_fetch")
	FIND(f_sys, "am_engine_sys")
	FIND(f_socket, "am_engine_socket")
	FIND(f_send, "am_engine_send")
	FIND(f_next, "am_engine_next")
	FIND(f_drop, "am_engine_drop")
	FIND(f_queue, "am_engine_queue")
	FIND(f_take, "am_engine_take")
#undef FIND
	return NULL;
}

static uint32_t am_abi(void) { return f_abi(); }
static void am_free(AmBytes bytes) { f_free(bytes); }
static uint64_t am_open(const uint8_t *options, size_t len, AmBytes *error) { return f_open(options, len, error); }
static int32_t am_wait(uint64_t engine, uint32_t millis, AmBytes *error) { return f_wait(engine, millis, error); }
static void am_close(uint64_t engine, uint32_t millis) { f_close(engine, millis); }
static int32_t am_describe(uint64_t engine, AmBytes *answer) { return f_describe(engine, answer); }
static int32_t am_fetch(uint64_t engine, const uint8_t *head, size_t head_len, const uint8_t *body, size_t body_len, uint64_t queue, uint64_t id) {
	return f_fetch(engine, head, head_len, body, body_len, queue, NULL, NULL, id);
}
static int32_t am_sys(uint64_t engine, const uint8_t *call, size_t call_len, const uint8_t *args, size_t args_len, uint64_t queue, uint64_t id) {
	return f_sys(engine, call, call_len, args, args_len, 0, queue, NULL, NULL, id);
}
static int32_t am_socket(uint64_t engine, const uint8_t *head, size_t head_len, uint64_t queue, uint64_t id) {
	return f_socket(engine, head, head_len, queue, NULL, NULL, id);
}
static int32_t am_send(uint64_t socket, uint32_t binary, const uint8_t *data, size_t len) { return f_send(socket, binary, data, len); }
static int32_t am_next(uint64_t stream, uint64_t queue, uint64_t id) { return f_next(stream, queue, NULL, NULL, id); }
static void am_drop(uint64_t stream) { f_drop(stream); }
static uint64_t am_queue(void) { return f_queue(); }
static int32_t am_take(uint64_t queue, uint32_t millis, uint64_t *id, AmBytes *answer) { return f_take(queue, millis, id, answer); }
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// libraryABI is the version of the functions of the library this client calls (`am_engine_abi`).
const libraryABI = 1

var loaded struct {
	once sync.Once
	path string
	err  error
}

// loadLibrary loads the library of the engine once : the one found from the environment and the folder.
func loadLibrary(cwd string) error {
	loaded.once.Do(func() {
		path, err := LibraryPath(cwd)
		if err != nil {
			loaded.err = err
			return
		}
		named := C.CString(path)
		defer C.free(unsafe.Pointer(named))
		if why := C.am_load(named); why != nil {
			loaded.err = fmt.Errorf("the API Maker engine library at %s could not be loaded : %s", path, C.GoString(why))
			return
		}
		if found := uint32(C.am_abi()); found != libraryABI {
			loaded.err = fmt.Errorf("the API Maker engine library at %s speaks version %d of its functions, this client %d : update both", path, found, libraryABI)
			return
		}
		loaded.path = path
		startTaking()
	})
	return loaded.err
}

// libraryLoaded says whether this process loaded the library of the engine : it is loaded once.
func libraryLoaded() bool { return loaded.path != "" }

// pointer is the first byte of a slice as the library takes it : nil for none. The library copies what it keeps
// before it returns, so nothing of Go is held after the call.
func pointer(data []byte) *C.uint8_t {
	if len(data) == 0 {
		return nil
	}
	return (*C.uint8_t)(unsafe.Pointer(&data[0]))
}

// taken copies the bytes the library gave and gives them back.
func taken(given C.AmBytes) []byte {
	if given.ptr == nil {
		return nil
	}
	data := C.GoBytes(unsafe.Pointer(given.ptr), C.int(given.len))
	C.am_free(given)
	return data
}

// The queue every answer of this process comes into, and who waits for each.
var answers struct {
	queue   uint64
	waiting sync.Map // number → chan []byte
	next    atomic.Uint64
}

// startTaking starts the goroutine which takes the answers of the queue, on a thread of its own, and hands each to the
// goroutine which waits for it.
func startTaking() {
	answers.queue = uint64(C.am_queue())
	go func() {
		for {
			var id C.uint64_t
			var given C.AmBytes
			switch C.am_take(C.uint64_t(answers.queue), 1000, &id, &given) {
			case 1:
				data := taken(given)
				if waiting, ok := answers.waiting.LoadAndDelete(uint64(id)); ok {
					waiting.(chan []byte) <- data
				}
			case 0:
			default:
				return
			}
		}
	}()
}

// errNotAsked says the library could not be asked (no such engine, the process can run no engine).
var errNotAsked = errors.New("the API Maker engine of this process could not be asked")

// ask sends something whose answer comes into the queue, and waits for it : the context can stop the wait (an answer
// which comes later is let go, and its stream with it).
func ask(ctx context.Context, send func(queue, id uint64) bool) ([]byte, error) {
	id := answers.next.Add(1)
	waiting := make(chan []byte, 1)
	answers.waiting.Store(id, waiting)
	if !send(answers.queue, id) {
		answers.waiting.Delete(id)
		return nil, errNotAsked
	}
	select {
	case data := <-waiting:
		return data, nil
	case <-ctx.Done():
		go func() {
			if answer, err := readAnswer(<-waiting); err == nil && answer.Streamed {
				C.am_drop(C.uint64_t(answer.Stream))
			}
		}()
		return nil, ctx.Err()
	}
}

// The engines of this process, by their folder.
var engines struct {
	lock     sync.Mutex
	byFolder map[string]*Engine
}

// OpenEngine gives the engine of a project folder in this process : opened the first time, the same one after. It
// starts beside the app : the requests wait until it answers (Engine.Wait waits for it). Close it when the app ends.
func OpenEngine(folder string, options EngineOptions) (*Engine, error) {
	engines.lock.Lock()
	defer engines.lock.Unlock()
	if known, ok := engines.byFolder[folder]; ok {
		if known.listen != options.Listen {
			return nil, fmt.Errorf("the API Maker engine of %s runs in this process with Listen %v : open it the same way", folder, known.listen)
		}
		return known, nil
	}
	if err := loadLibrary(folder); err != nil {
		return nil, err
	}
	log := options.Log
	if log == "" {
		log = "file"
	}
	said, err := marshalJSON(map[string]any{"project": folder, "listen": options.Listen, "log": log})
	if err != nil {
		return nil, err
	}
	var why C.AmBytes
	id := uint64(C.am_open(pointer(said), C.size_t(len(said)), &why))
	if id == 0 {
		return nil, errors.New(string(taken(why)))
	}
	engine := &Engine{id: id, folder: folder, listen: options.Listen}
	if engines.byFolder == nil {
		engines.byFolder = map[string]*Engine{}
	}
	engines.byFolder[folder] = engine
	return engine, nil
}

// Wait waits at most `patience` until the engine answers : nil once it does ; why it could not start ; an error which
// says it still starts when the time is up.
func (e *Engine) Wait(patience time.Duration) error {
	var why C.AmBytes
	switch C.am_wait(C.uint64_t(e.id), C.uint32_t(patience.Milliseconds()), &why) {
	case 1:
		return nil
	case 0:
		return fmt.Errorf("the engine of %s still starts after %v", e.folder, patience)
	default:
		return errors.New(string(taken(why)))
	}
}

// Describe gives what the engine says of itself : its project, its keys, `api` (where it answers). It waits until the
// engine answers.
func (e *Engine) Describe() (map[string]any, error) {
	var given C.AmBytes
	said := C.am_describe(C.uint64_t(e.id), &given)
	text := taken(given)
	if said != 1 {
		return nil, errors.New(string(text))
	}
	var described map[string]any
	if err := unmarshalJSON(text, &described); err != nil {
		return nil, err
	}
	return described, nil
}

// Fetch sends a request to the engine : its answer (a stream when its body comes in pieces).
func (e *Engine) Fetch(ctx context.Context, method, target string, headers [][2]string, body []byte) (*Answer, error) {
	head := writeHead(method, target, headers)
	data, err := ask(ctx, func(queue, id uint64) bool {
		return C.am_fetch(C.uint64_t(e.id), pointer(head), C.size_t(len(head)), pointer(body), C.size_t(len(body)), C.uint64_t(queue), C.uint64_t(id)) == 1
	})
	if err != nil {
		return nil, err
	}
	return readAnswer(data)
}

// Sys makes a call of g.sys (`args` : the list of its arguments as JSON) : the answer a runner is answered (a call
// which hands its rows over : a stream of lines).
func (e *Engine) Sys(ctx context.Context, call string, args []byte) (*Answer, error) {
	name := []byte(call)
	data, err := ask(ctx, func(queue, id uint64) bool {
		return C.am_sys(C.uint64_t(e.id), pointer(name), C.size_t(len(name)), pointer(args), C.size_t(len(args)), C.uint64_t(queue), C.uint64_t(id)) == 1
	})
	if err != nil {
		return nil, err
	}
	return readAnswer(data)
}

// Socket opens a socket of Realtime (`target` : /realtime/v1/websocket?apikey=…&vsn=…) : 101 and its stream, or why
// it was refused. Its messages : Next ; what the app says : Send ; Drop closes it.
func (e *Engine) Socket(ctx context.Context, target string, headers [][2]string) (*Answer, error) {
	head := writeHead("GET", target, headers)
	data, err := ask(ctx, func(queue, id uint64) bool {
		return C.am_socket(C.uint64_t(e.id), pointer(head), C.size_t(len(head)), C.uint64_t(queue), C.uint64_t(id)) == 1
	})
	if err != nil {
		return nil, err
	}
	return readAnswer(data)
}

// Send says a message on a socket : false once it is closed.
func (e *Engine) Send(socket uint64, data []byte, binary bool) bool {
	kind := C.uint32_t(0)
	if binary {
		kind = 1
	}
	return C.am_send(C.uint64_t(socket), kind, pointer(data), C.size_t(len(data))) == 1
}

// Next gives the next piece of a stream or of a socket : its kind (PieceEnd once there is none) and its bytes.
func (e *Engine) Next(ctx context.Context, stream uint64) (byte, []byte, error) {
	piece, err := ask(ctx, func(queue, id uint64) bool {
		return C.am_next(C.uint64_t(stream), C.uint64_t(queue), C.uint64_t(id)) == 1
	})
	if err != nil {
		return PieceFailed, nil, err
	}
	if len(piece) == 0 {
		return PieceEnd, nil, nil
	}
	return piece[0], piece[1:], nil
}

// Drop lets a stream go before its end, or closes a socket : a piece which is awaited comes at once, as PieceEnd.
func (e *Engine) Drop(stream uint64) {
	C.am_drop(C.uint64_t(stream))
}

// CloseAll closes every engine of this process, each waiting at most `patience` while it finishes what its requests
// left behind (the locks of its schedulers and of Realtime, its sandboxes) : what an app does as it ends.
//
//	defer apimaker.CloseAll(5 * time.Second)
func CloseAll(patience time.Duration) {
	engines.lock.Lock()
	open := make([]*Engine, 0, len(engines.byFolder))
	for _, engine := range engines.byFolder {
		open = append(open, engine)
	}
	engines.lock.Unlock()
	for _, engine := range open {
		engine.Close(patience)
	}
}

// Close closes this open of the engine : the last one stops it, waiting at most `patience` while it finishes what its
// requests left behind (the locks of its schedulers, its sandboxes).
func (e *Engine) Close(patience time.Duration) {
	engines.lock.Lock()
	if engines.byFolder[e.folder] == e {
		delete(engines.byFolder, e.folder)
	}
	engines.lock.Unlock()
	C.am_close(C.uint64_t(e.id), C.uint32_t(patience.Milliseconds()))
}
