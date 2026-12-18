<!-- names:title -->
# github.com/sava-info-systems/api-maker-ee-client/v4 : Go
<!-- /names:title -->

Keep your Supabase client of Go, and run your project on the API Maker engine of your app's `api_maker/` folder.

<!-- names:install -->
```sh
go get github.com/sava-info-systems/api-maker-ee-client/v4
```

```go
import (
    apimaker "github.com/sava-info-systems/api-maker-ee-client/v4"
    "github.com/supabase-community/supabase-go"
)
```
<!-- /names:install -->

```go
client, err := apimaker.HTTPClient(os.Getenv("SUPABASE_URL"), apimaker.Options{})
if err != nil { log.Fatal(err) }
defer apimaker.CloseAll(5 * time.Second)
request, _ := http.NewRequest("GET", os.Getenv("SUPABASE_URL")+"/rest/v1/tasks?select=id,title", nil)
request.Header.Set("apikey", os.Getenv("SUPABASE_ANON_KEY"))
answer, err := client.Do(request)
```

- For a local URL, the engine of `./api_maker` runs inside the program : the requests of the `*http.Client` reach it by
  calls of the engine's library, never over HTTP. A client of Supabase which takes an `*http.Client` is given this one.
  For a URL of another machine, `HTTPClient` gives `http.DefaultClient`. The keys stay yours : the engine takes the
  same ones.
- `apimaker.Options{Engine: "auto" | "local" | "remote" | "off", Project: "./api_maker", Listen: false}` : only when
  the defaults do not fit. `Listen` opens the ports of the project too (its API, its admin panel) : one process of a
  machine may.
- `apimaker.OpenEngine(folder, apimaker.EngineOptions{})` gives the engine itself : `Fetch`, `Sys`, and the sockets of
  Realtime (`Socket`, `Send`, `Next`). `CloseAll` stops the engines as the program ends.
- `API_MAKER=off` : the URL as it is, plain Supabase, in one variable.
- The library of the engine : `AM_ENGINE_LIBRARY`, else next to `AM_ENGINE_PATH` or to `api_maker_be` on the `PATH`,
  else the engine package of the machine in `node_modules`.
- The package needs Go's own library and cgo (`CGO_ENABLED=1` and a C compiler) : without cgo, it says so.

## `g` : the calls of the code of API Maker

`g.Sys` of a custom API written in Go, in the app : the same calls, structs and answers (the package `am` is the one the
runner of Go gives code).

```go
import (
    apimaker "github.com/sava-info-systems/api-maker-ee-client/v4"
    "github.com/sava-info-systems/api-maker-ee-client/v4/am"
)

g := apimaker.NewG(apimaker.GOptions{}) // the engine of ./api_maker, in this program : nothing is reached before the first call
notes, err := g.Sys.Db.Gen.GetAllGen(am.GetAll{Instance: "supabase", Database: "postgres", Collection: "public.notes", Limit: 10})
err = g.Sys.Db.Gen.QueryByStreamGen(am.Query{Instance: "supabase", Database: "postgres", Collection: "public.notes"}, func(row am.M) error { return nil })
_, err = g.Sys.Cache.SetKey("greeting", "hello", 60)
```

- With a local URL or none, each call is a call of the library of the engine of `./api_maker`, with no key.
  `GOptions{URL: …, Key: …}` (or `SUPABASE_URL` and `SUPABASE_SECRET_KEY`) reaches an engine of another machine over
  HTTP, with the project's secret key. `g` is for a server. A call which fails gives an `*am.Errors`.
- A table made by a migration has no schema of API Maker : its calls are the ones of `g.Sys.Db.Gen`.

The rules are the ones of every adapter of API Maker (`clients/spec`). Tests : `go test ./...` (on a real engine in the
program : `AM_TEST_LIBRARY_PROJECT=<api_maker folder> AM_TEST_G_PROJECT=<api_maker folder>
AM_ENGINE_LIBRARY=<libam_engine> go test ./...`).
