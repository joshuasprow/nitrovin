# The C library

`libnitrovin` is the decoder as a C shared library, for any language with a
C FFI. It speaks the stdio surface's JSON: `nitrovin_decode` takes one
request line, a decode, a translation, a list, a fit, a stocked request or an acceptance, and returns the reply line
`nitrovin stdio` would write, built by the same Go function, so the two
cannot drift apart. The ABI is fixed by
[the C ABI contract](api/README.md#c-abi-libnitrovin-nitrovinh); this page
is how to use it.

## Get it

Each [nitrovin release](https://github.com/joshuasprow/nitrovin/releases)
has one archive per platform, holding the library, `nitrovin.h`, `LICENSE`
and `NOTICE`:

| Archive | Library | Needs |
| --- | --- | --- |
| `libnitrovin_<version>_linux_amd64.tar.gz`, `…_linux_arm64.tar.gz` | `libnitrovin.so` | glibc 2.17 or newer; not musl |
| `libnitrovin_<version>_darwin_amd64.tar.gz`, `…_darwin_arm64.tar.gz` | `libnitrovin.dylib` (install name `@rpath/libnitrovin.dylib`) | macOS 11 or newer |
| `libnitrovin_<version>_windows_amd64.zip`, `…_windows_arm64.zip` | `libnitrovin.dll` | the Universal CRT |

The library carries no data, so it is 3–4 MB instead of the CLI's 70 MB.
Download an artifact, the data file, from a
[nitrovin-data release](https://github.com/joshuasprow/nitrovin-data/releases);
any month of the same format major loads. Verify both downloads as the
[README](../README.md#verify-a-release) shows.

```sh
gh release download v0.1.2 -R joshuasprow/nitrovin -p 'libnitrovin_0.1.2_darwin_arm64.tar.gz'
tar -xzf libnitrovin_0.1.2_darwin_arm64.tar.gz
gh release download v1.202610.1 -R joshuasprow/nitrovin-data -p nitrovin-2026_10.artifact
```

## C

With the README's [`decode.c`](../README.md#c-library) beside the library:

```sh
cc -Wall -Wextra -o decode decode.c -L. -lnitrovin -Wl,-rpath,.
./decode
```

The same two commands build and run it on Linux against `libnitrovin.so`.

## Python (ctypes)

```python
import ctypes, json

lib = ctypes.CDLL("./libnitrovin.dylib")  # libnitrovin.so on Linux, libnitrovin.dll on Windows
lib.nitrovin_open.restype = ctypes.c_void_p
lib.nitrovin_open.argtypes = [ctypes.c_char_p, ctypes.POINTER(ctypes.c_void_p)]
lib.nitrovin_decode.restype = ctypes.c_void_p
lib.nitrovin_decode.argtypes = [ctypes.c_void_p, ctypes.c_char_p]
lib.nitrovin_free.argtypes = [ctypes.c_void_p]
lib.nitrovin_close.argtypes = [ctypes.c_void_p]

err = ctypes.c_void_p()
h = lib.nitrovin_open(b"nitrovin-2026_10.artifact", ctypes.byref(err))
if not h:
    raise OSError(ctypes.string_at(err.value).decode())
p = lib.nitrovin_decode(h, json.dumps({"vin": "1HGCM82633A004352"}).encode())
reply = json.loads(ctypes.string_at(p))
lib.nitrovin_free(p)
print(reply["decode"]["attributes"]["Make"], reply["decode"]["model_year"])
lib.nitrovin_close(h)
```

```text
HONDA 2003
```

Declare every return type as `c_void_p`, not `c_char_p`: ctypes would copy
a `c_char_p` into a Python string and lose the pointer `nitrovin_free`
needs.

### Vocabularies

`nitrovin_open_vocab` opens the artifact with vocabularies, extension sets,
declared spines and a catalog loaded beside it, the files or directories
`--vocab` takes; a request with `"op": "translate"`, `"op": "list"` or
`"op": "fit"` then answers from them
([Translation](api/README.md#translation-translate),
[Listing](api/README.md#listing-list), [Fit](api/README.md#fit-fit)):

```python
lib.nitrovin_open_vocab.restype = ctypes.c_void_p
lib.nitrovin_open_vocab.argtypes = [ctypes.c_char_p, ctypes.POINTER(ctypes.c_char_p),
                                    ctypes.c_size_t, ctypes.POINTER(ctypes.c_void_p)]

paths = (ctypes.c_char_p * 1)(b"vocab/")  # a directory of *.jsonl
h = lib.nitrovin_open_vocab(b"nitrovin-2026_10.artifact", paths, 1, ctypes.byref(err))
if not h:
    raise OSError(ctypes.string_at(err.value).decode())
req = {"op": "translate", "from": "1GCVKREC6EZ123456", "to": ["fleet"]}
p = lib.nitrovin_decode(h, json.dumps(req).encode())
reply = json.loads(ctypes.string_at(p))
lib.nitrovin_free(p)
print([e["entry"] for e in reply["translation"]["to"][0]["entries"]])
lib.nitrovin_close(h)
```

```text
[{'make': 'Chevy', 'model': 'Silverado'}]
```

That is with the repository's `testdata/vocab` as `vocab/`. In C the paths
are a `const char *` array and its length. With a catalog loaded too (the
synthetic one is `testdata/vocab/fitment`), `{"op": "fit", "from":
"1D7RV1GT5AS123456", "part": {"spine": "part-types", "id": "mirror"}}`
answers `{"fit": {"status": "found", "candidates": […], …}}`; on a handle
without a catalog, `{"fit": {"status": "no-catalog", …}}`. Stock files load
the same way (the synthetic shelf and yard are `testdata/vocab/stock`): a
fit with `"stock": ["shelf", "yard"]` gives each candidate its `shelf` and
`yard` lists, each row's `fields` in the order its source's header
declares ([Stock](vocabularies.md#stock)): a host that reads a reply
into an ordered map keeps it. The library reads stock files only, never a
database: a connector's file ([Connectors](vocabularies.md#connectors))
loads, and answers each of its lists `unavailable`, `this build reads
stock files only: a connector needs the nitrovin binary`.

Profiles load the same way too (the synthetic partners are
`testdata/vocab/profile`, and `testdata/vocab/acceptance` holds the part
and vehicle vocabularies a yard's rows name): `{"op": "acceptance",
"rows": […], "vocabularies": {…}}` scores the rows against them. A row
without a VIN names its vehicle as an entry of the vehicle vocabulary
`vocabularies.vehicle` names, with an optional model year (#452):
`{"vehicle": "make=DODGE&model=RAM+1500", "year": 2010}` with
`"vocabularies": {"vehicle": "yard-vehicles"}` reaches the partners'
entries a 2010 Ram's VIN does. A vocabulary of one field takes the
value alone; one of several takes every field as a URL query encodes
it ([Acceptance](api/README.md#acceptance-acceptance)).

## The rules

- **Requests and replies** are one JSON object each, UTF-8 and
  NUL-terminated: a request is a stdio line, a decode (`{"id": …, "vin": …,
  "model_year": …, "shape": …, "full": …, "now": …}`) or, with `"op":
  "translate"`, `"op": "list"`, `"op": "fit"`, `"op": "stocked"` or
  `"op": "acceptance"`, a translation, a list, a fit, the yards'
  best-stocked vehicles or an inventory scored against the loaded
  profiles; a reply is
  `{"id": …, "decode": {…}}`, `{"id": …, "translation":
  {…}}`, `{"id": …, "list": {…}}`, `{"id": …, "fit": {…}}`, `{"id": …,
  "stocked": {…}}`, `{"id": …, "acceptance": {…}}` or `{"id": …,
  "error": {…}}`. A refused request
  is an `error` reply, never a NULL.
- **`nitrovin_info(h)`** returns the `/v1/info` object: decoder version,
  data month, artifact hash, the element table, and the vocabularies the
  handle loaded with their drift counts (`[]` for `nitrovin_open`). A
  library has no stderr, so drift shows only there.
- **A vocabulary fault fails the open**: `nitrovin_open_vocab` returns NULL
  with `*err` naming the file and line, as `--vocab` refuses.
- **Free every string** the library returns with `nitrovin_free`, never your
  own `free()`. On Windows a host built against another C runtime corrupts
  its heap otherwise.
- **Handles are thread-safe.** Decode from as many threads as you like on
  one handle. Two handles may hold two data months in one process.
- **A handle never changes.** Its files are the ones it opened: only
  `nitrovin serve` reads a stock file again while it runs (ADR 0029). Open
  another handle to read a new one.
- **Never unload the library** (`dlclose`, `FreeLibrary`,
  `NativeLibrary.Free`): it starts the Go runtime when it loads, and Go
  cannot be unloaded ([golang/go#11100](https://github.com/golang/go/issues/11100)).
- **Bad handles do not crash.** A NULL handle, or a panic inside a decode,
  gets an `#internal` error reply; `nitrovin_info(NULL)` is NULL;
  `nitrovin_free(NULL)` and `nitrovin_close(NULL)` do nothing. Using a
  handle after `nitrovin_close` is undefined.

## How it is tested

`.github/workflows/libnitrovin.yml` builds all six libraries with `zig cc`
on one Linux job (`scripts/libnitrovin.sh`) and loads each one through
ctypes on its own native runner: Linux, macOS and Windows on amd64 and
arm64. On each, 42 requests (decodes, and a fit with no catalog) must give byte for byte the replies
`nitrovin stdio` gives, again from 8 threads on one handle, and a second
handle must not disturb the first
([#44](https://github.com/joshuasprow/nitrovin/issues/44)). Then a handle
from `nitrovin_open_vocab` with `testdata/vocab`, the synthetic catalog
in `testdata/vocab/fitment`, its stock in `testdata/vocab/stock`,
`testdata/vocab/stock/order` and `testdata/vocab/stock/vin`, and the
partners in `testdata/vocab/profile` and `testdata/vocab/acceptance` must
give the replies `nitrovin --vocab testdata/vocab --vocab
testdata/vocab/fitment --vocab testdata/vocab/stock --vocab
testdata/vocab/stock/order --vocab testdata/vocab/stock/vin --vocab
testdata/vocab/profile --vocab testdata/vocab/acceptance stdio` gives to
decodes, translations, lists, fits (with stock among them), acceptances
(rows naming their vehicle by VIN, and by make, model and year, and a
shelf whose header says `acceptance_vehicle` among them) and refused
lines, in order and from 8
threads, and a stock row's `fields` in the order its header declares
([#138](https://github.com/joshuasprow/nitrovin/issues/138),
[#241](https://github.com/joshuasprow/nitrovin/issues/241),
[#243](https://github.com/joshuasprow/nitrovin/issues/243),
[#390](https://github.com/joshuasprow/nitrovin/issues/390),
[#452](https://github.com/joshuasprow/nitrovin/issues/452),
[#466](https://github.com/joshuasprow/nitrovin/issues/466)).
