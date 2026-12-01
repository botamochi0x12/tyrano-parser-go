# TyranoScript Support

[← README](../README.md)

What the parser understands, and where it deliberately stops.

## Project layout

The loader expects a standard TyranoScript layout:

```text
project/
└── data/
    ├── scenario/
    │   ├── first.ks
    │   └── title.ks
    └── system/
        └── Config.tjs
```

`loader.DiscoverRoot` walks upward from a starting directory until it finds
`data/scenario/` or `data/system/Config.tjs`. `loader.LayoutFrom` uses an
explicit project root and requires `data/scenario/`.

## Scenario files

`.ks` files are parsed into KAG-compatible JSON-shaped structs. The parser reads
a scenario the way the engine's own `kag.parser.js` does, because the engine's
reading is the only definition of what a scenario means. The expected results in
`parser/engine_parity_test.go` come from running that file on the same input.

### How a line is read

Each line is trimmed, then read by how it starts:

| Line | Reading |
| ---- | ------- |
| `;…` | comment |
| `/*` … `*/` | block comment, only when each delimiter is alone on its line |
| `*name\|description` | label; a bare `*` is a label with an empty name |
| `#name:face` | the `chara_ptext` tag that sets the speaker |
| `@tag …` | a tag |
| anything else | text and `[tag …]`s, in the order written |

The engine never rejects a line, so neither does the parser. Where the engine's
reading is almost certainly not what the author meant, the parser keeps that
reading and adds a warning. The readings that are easy to get wrong:

- **A tag never continues onto the next line.** A `[tag` with no `]` on its
  line is a tag made of what that line holds, and the lines after it are text.
- **Only a half-width space separates parameters.** A tab or a full-width space
  becomes part of the name or value beside it.
- **A quote left open takes the rest of the tag**, later tags on the line
  included.
- **A backslash makes the next character literal.** `\[` in text is a bracket,
  not the start of a tag. There are no `\n`-style escapes.
- **A leading `_` is dropped.** It only keeps the indentation after it.
- **`/* note */` on one line is text**, not a comment.

A byte order mark at the start of a file is ignored.

### Where the output differs from the engine's

The reading is the engine's; the shape of the output is not always. These
differences are deliberate:

- The body of `[iscript] … [endscript]` is one `script_content` element. The
  engine emits a text element per line, and reads a body line that starts with
  `*`, `#` or `@` as a label, a speaker line or a tag.
- A script block ends at an `endscript` tag. The engine ends it at any line
  that contains the word, a comment or a string literal included.
- `[]` is reported as an error and dropped. The engine keeps a tag with an
  empty name.
- A label element has its name in `val`. The engine puts the name in
  `pm.label_name` and the label's description in `val`.
- A text element has an empty `pm`. The engine repeats the text in `pm.val`.
- `if`, `elsif`, `else` and `endif` carry no `deep_if`. The engine numbers
  their nesting depth in `pm.deep_if`. Both report a scenario whose `if` and
  `endif` counts differ; the parser reports it as an `UnmatchedIfError`.
- Lines are numbered from 1. The engine numbers them from 0.

### Spaces in parameter values

A project's `Config.tjs` sets `KeepSpaceInParameterValue`, and the engine reads
every parameter value in that project accordingly:

| Level | A value such as `" f.a = 1 "` becomes |
| ----- | ------------------------------------- |
| `1` | `f.a=1` — every half-width space is removed, unless the value is quoted with backquotes |
| `2`, or not set | `f.a = 1` — both ends are trimmed |
| `3` | ` f.a = 1 ` — kept as written |

`scan` and `scenario` read the level from the project a file belongs to. From
Go, pass the parsed config to `loader.ParserForConfig`, or set
`ParserOptions.KeepSpaceInParameterValue` yourself.

### References

References are extracted from `[jump]`, `[call]`, `[link]`, `[glink]`,
`[button]`, `[clickable]`, `[plugin]` and `[sleepgame]`, and the project scan
reports:

- referenced scenarios that do not exist
- labels that do not exist in the scenario a reference lands in

A storage is read as the engine reads it, relative to `data/scenario/`, so
`../others/plugin/theme/config.ks` is followed like any other. `[plugin name=x]`
is a call into `../others/plugin/x/init.ks`, or into the `storage` it names. A
storage that climbs out of the project root is not followed and is reported as
missing: a project is untrusted input.

A storage whose file exists under another letter case — `system/_cg.ks` for
`system/_CG.ks` — is followed with a warning. It opens on Windows, where these
games are built, and fails wherever file names are case-sensitive.

Which scenario a label is looked up in depends on the reference:

| Reference | Scenario its label must be in |
| --------- | ----------------------------- |
| names a storage | that scenario |
| `jump` or `call` without a storage | the scenario it is written in; in a macro body, the scenario that defines the macro |
| a choice without a storage | whichever scenario is waiting when the player clicks |

The last one cannot be read off the script — a title button is often drawn
just before a jump to the scenario that waits — so for such a choice only a
label that no scenario defines is reported.

A target becomes a label name as it does in the engine: `*end`, `end` and
`**end` all name the label `end`, and `*` alone is the top of the file.

Dynamic runtime references such as `storage=&tf.storage` are skipped rather than
reported, because their target is only known at runtime. They still appear in
the scan output, flagged through the `dynamic` and `resolved` fields described
in the [CLI reference](cli.md#reference-records).

A branch also carries the wording a player reads: the `text` parameter of a
button-style tag, or the body of a `[link] … [endlink]` pair.

## Macros

`[macro name="..."] … [endmacro]` definitions are collected across the whole
project, and a call to one is expanded before references are collected. A choice
authored as:

```text
[macro name="sel"]
[link storage=%storage target=%target]%text[endlink]
[endmacro]

[sel storage="route_a.ks" target="*good_end" text="森へ行く"]
```

reports `storage=route_a.ks`, `target=*good_end` and `text=森へ行く` against the
call site, rather than the unbound `%storage` placeholder or the equivalent
`&mp.storage` reference the macro body may use instead.

Supported binding forms inside a macro body:

- `%name` — the argument the call site passes
- `%name|default` — that argument, or the default when the call site omits it
- `&mp.name` — the same argument written as a runtime reference
- `%name` inside body text, so `%nameに会う` becomes `アリスに会う`

A `storage` or `target` the call site never binds is empty, as it is in the
engine: `%storage` becomes `""` and `%storage|title.ks` becomes `title.ks`. The
same holds outside a macro. A `text` parameter is read like body text. A `%name` in
body text, or an `&mp.name` reference, that nothing binds keeps its placeholder
and is listed in the reference's `dynamic` field. Nested macros expand up to 8 levels deep, and a
macro that calls itself stops rather than looping.

A bare `*` on a tag inherits the enclosing macro's arguments. Explicit values
overwrite that argument table and remain visible to later tags in the same
macro. A nested macro call restores its caller's arguments when it returns.

References written inside a macro body are not reported at the definition site:
they are templates, and only become branches once called.

## Config.tjs

Real TyranoScript configs use a leading semicolon as the assignment marker:

```tjs
// comment
;System.title = "My Game";
;scWidth = 1280
;userFace = Quicksand, "Yu Gothic", sans-serif; // inline comment
;url = "http://example.com/path";
```

Supported behavior:

- leading `;` assignment prefix
- optional trailing `;`
- dotted keys
- quoted and unquoted values
- quote-aware `//` inline comment stripping, which leaves `http://` inside a
  quoted value intact
- raw string preservation for expressions such as `960-32`

## Out of scope

- full TJS evaluation
- legacy non-UTF-8 encodings
