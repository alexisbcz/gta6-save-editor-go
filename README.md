# gta6-save-editor-go

A command-line save editor for GTA VI story saves, written in Go. It is a port of Ethan Aldrich's browser editor,
[0x000NULL/gta6-save-editor](https://github.com/0x000NULL/gta6-save-editor) (MIT), to a library and a single
`gta6save` binary. It has no dependencies outside the Go standard library and no cgo.

This is unofficial. It is not affiliated with or endorsed by Rockstar Games or Take-Two Interactive, nor by the authors
of the emulators named below. Back up your saves.

## What it supports

- Saves of build **v1.0.2.1 on Xbox Series**: the story containers (`SARC0000`…), `Player` and `SettingsProfileSettings`.
- The saves folder layouts of **VIctory** (the unzipped F1 EXPORT SAVE zip), **larp** (`Larp\data\7952987A\saves`)
  and **VODKA** (`%LOCALAPPDATA%\larp\data\7952987A`, or `data\7952987A` beside `vodka.exe` for a portable install).
  Point the tool at the `saves` folder, or at any folder above it.
- PlayStation saves (`sdimg_…`) can't be opened: they are encrypted with the console's own key.

## Install

    go install github.com/alexisbcz/gta6-save-editor-go/cmd/gta6save@latest

## Web version

**https://gta6save.richelieu.cloud** runs the same code compiled to WebAssembly, in your browser: you pick the
upstream page (it stays in the browser's own storage) and your saves folder or a zip, and edits come back as a zip of
the edited folder, next to a zip of the original. Nothing is uploaded, and the site hosts and fetches no game data.
Build it yourself with `web/build.sh` (output in `web/dist`, any static file server will do).

## The data step (`prepare`)

Opening a story save needs the game's white-box AES tables and its signing routine, and the story tools need the
story-flow graph, the block names, the save schema and the cash caps. All of that is derived from the game and belongs
to Rockstar, so **none of it is in this repository** and the tool never downloads it.

Upstream's built page, `editor.html`, carries that data. Get the page yourself (save it from the upstream project's
live page) and run:

    gta6save prepare --from editor.html

That reads the data out of the page, checks it (the signer is compiled and its parts must be where the page puts
them) and writes a data folder on your machine: `$GTA6_SAVE_DATA` if set, else your user config folder
(`~/Library/Application Support/gta6save/data` on macOS, `%AppData%\gta6save\data` on Windows,
`~/.config/gta6save/data` on Linux). `--data DIR` picks another folder for any command. Until this step is done, any
command that needs the data stops and says to run it.

The tool has no network features.

## Commands

Every command takes the saves folder. Story commands work on the story save the game opens (the one with the newest
header time) unless `--slot` names another container (`--slot SARC0001`). `--json` prints machine-readable output.

### info

    gta6save info ~/larp/saves

Lists each container: name, kind (story, player, settings), version folder, slot, label, header time, and for story
saves the completion %, load-menu word, block count and where the story is (chapter, next mission on offer). It marks
the story save the game opens, and warns if a save does not look like build 1.0.2.1 wrote it (header or document
version, `saveVersion`, unknown or missing blocks).

### missions

    gta6save missions ~/larp/saves
    gta6save missions ~/larp/saves --slot SARC0001 --json

Every mission by chapter with its state (`done`, `on offer`, `not yet`, `cut off`), id, graph node, and notes:
records ahead of the story, missions that start by themselves, what a mission waits for.

### complete

    gta6save complete ~/larp/saves coa_ship --dry-run
    gta6save complete ~/larp/saves coa_ship
    gta6save complete ~/larp/saves <node from the missions list>

Delivers the result of a mission that is on offer, as if it had been passed: by mission id, title or graph node. For
the final mission, `--ending B` delivers ending B (code 1); `--code N` delivers any result code.

### skip

    gta6save skip ~/larp/saves "chapter 3" --dry-run
    gta6save skip ~/larp/saves coa_raid
    gta6save skip ~/larp/saves end --ending A

Moves the story forward to a mission (it ends on offer), to the start of a chapter (`"chapter 2"` … `"chapter 5"`), or
to the end of the story (`end`). Flags:

- `--ending A|B`: the Protective Custody outcome the skip delivers (default A).
- `--pass-target`: also deliver the target's result (for a mission that starts by itself).
- `--no-epilogue`: with `end`, stop before the last The End of the Road.
- `--no-place`: with `"chapter 2"`, keep the character and spot the save has. By default the skip makes Lucia the
  character you play at the chapter's start spot, as the game does.
- `--keep-ahead`: keep completion records that are ahead of the story (by default they count as not there and the
  passes rewrite them).
- `--give jason|lucia|stash|nobody|auto`: who gets the award cash of the missions passed, capped (default `auto`, the
  pocket with the most room).

### rewind

    gta6save rewind ~/larp/saves "chapter 2" --dry-run

Goes back: resets what the story graph and the pass hook own to the game's first autosave of a new game, then skips
forward to the target. Upstream marks this as passing its tests but not yet loaded in the game.

### money

    gta6save money ~/larp/saves
    gta6save money ~/larp/saves set lucia 20000
    gta6save money ~/larp/saves set savings 600000
    gta6save money ~/larp/saves set checking 200000 --add-stacks
    gta6save money ~/larp/saves fix checking
    gta6save money ~/larp/saves max

Jason's and Lucia's wallets, Jason's home stash, BuckMe checking and Family Savings, as upstream's Money tab.
Checking and savings are one cash stack per tier, each with its own cap: `set` takes the total and fills the tiers in
order (what does not fit in the stacks the save has is left out and reported), brings the stat copy to the total (also
when the stacks already held it), and adds one bank ledger entry. A save may have no checking stack at all (the
account was never paid into), and then `set checking` fails: `--add-stacks` first adds the checking tier stacks the
amount needs, empty, each with a new id. `fix` moves the extra of a tier over its cap into the higher tiers (the game only counts savings goals
and raises the checking limit when the tiers are right). `max` sets every wallet to the most it holds. Amounts may be
written `$20,000`. An empty wallet has no stack in the save, so it can't be set.

### export and import

    gta6save export ~/larp/saves -o story.json
    gta6save export ~/larp/saves --slot SettingsProfileSettings -o settings.json
    gta6save import ~/larp/saves story.json --dry-run
    gta6save import ~/larp/saves story.json

`export` writes a container's blocks as one JSON file (story: every block with its hash and name; settings: the
document; player: its words). Each block is the game's own JSON, only indented, so every number, string and key stays
exactly as written. `import` puts the file back: blocks equal to the save are left byte for byte, changed ones must be
valid JSON. If a changed block is one of the story blocks, it is run through the story skip's own checks and any
problem is printed.

## Safety

- **Close the game before writing.** The game keeps its saves open and writes them on its own.
- `--dry-run` on every writing command shows what would change and writes nothing.
- Before writing, every changed container is rebuilt and opened again: sizes, checksums, decryption and the decoded
  document must all match the edit (upstream's self-check). Then a zip of every file of the folder as it was is written
  (`--backup-dir`, default `<user config dir>/gta6save/backups`) and read back. Only then are the files replaced, each
  read back after writing. To undo, unzip the backup over the folder.
- An edited story save gets the current time in its header, so the game opens it. When the completion records change,
  the header's label, completion and load-menu word are updated the way the game's autosave writes them.
- A save that does not look like build 1.0.2.1 wrote it is not written unless you pass `--force`: an edit may not load.

## Limits (from upstream)

- Only build **v1.0.2.1** (Xbox Series). The data, the schema and the story graph are that build's; a new game build
  needs a new upstream page.
- A skip doesn't give you what the skipped missions' own scripts hand out: bank ledger entries, items, vehicles,
  contacts and texts, unlocks, social and news, heist and payment records, objective records, script-only tokens, and a
  few stats and counters. It writes the story graph, the completion records, the discovery entries, the story stats and
  the award cash.
- Targets the replay from a new game can't reach are refused (a branch decided by play). Many side jobs off the main
  chain can't be reached. Side jobs that a skip to the end never starts keep their records, and can bring the story % to
  100 before the end.
- Protective Custody's two outcomes are read from its script; upstream has not checked them in the game.
- Upstream has loaded in the game: rebuilt saves, skips to the starts of chapters 2 to 5 and to the end, and a chapter 2
  start as Lucia. Not tested by upstream: playing missions by hand after a skip, the skipped missions' rewards, and
  going back (`rewind`) in the game.
- The load menu may show the old mission name for some targets until the game's first autosave; the tool says when.

## How it is checked

The port was checked against upstream's JavaScript on real build 1.0.2.1 saves, which are not in this repository:
the signer's tags, rebuilt containers byte for byte, the mission list, and complete, skip, rewind and money edits
(blocks, reports, header words and containers equal to what upstream's code produces).

The repository's tests are plain unit tests (JSON, LZ4, JSAV, zip, hashes) plus integration tests that need a prepared
data folder and a saves folder. They skip themselves unless both are given:

    go test ./...
    GTA6_SAVE_DATA=~/path/to/data GTA6_TEST_SAVES=~/path/to/saves go test ./...

The integration tests work on a temporary copy and never write to `GTA6_TEST_SAVES`.

## Library

The packages can be used on their own: `savecore` (containers, AES-CTR, LZ4, JSAV), `wbsign` (runs the signer from the
prepared data), `storyskip` (the story engine), `editor` (folders, money, export and import, backups), `gamedata`
(`prepare` and loading the data folder), `jsonx` (lossless JSON with JavaScript semantics).

## Licence

MIT, see [LICENSE](LICENSE). The original editor is Copyright (c) 2026 Ethan Aldrich.
