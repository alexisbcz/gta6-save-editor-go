// Command gta6save edits GTA VI story saves (Xbox Series build v1.0.2.1, as VIctory, larp and VODKA store them).
// A Go port of github.com/0x000NULL/gta6-save-editor by Ethan Aldrich (MIT).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/alexisbcz/gta6-save-editor-go/editor"
	"github.com/alexisbcz/gta6-save-editor-go/gamedata"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
	"github.com/alexisbcz/gta6-save-editor-go/storyskip"
)

const usage = `gta6save: edit GTA VI story saves (Xbox Series v1.0.2.1; VIctory, larp and VODKA layouts)

  gta6save prepare --from editor.html        read the game data out of the upstream page you downloaded
  gta6save info <saves dir>                   containers, labels, times, which story save the game opens
  gta6save missions <saves dir>               every mission with its chapter and state
  gta6save complete <saves dir> <mission>     deliver an on-offer mission's result
  gta6save skip <saves dir> <target>          move the story forward to a mission, "chapter N" or "end"
  gta6save rewind <saves dir> <target>        go back in the story to a mission or "chapter N"
  gta6save money <saves dir> [get]            wallets, home stash, checking and savings
  gta6save money <saves dir> set <who> <amount>   who: jason, lucia, stash, checking, savings
  gta6save money <saves dir> fix <checking|savings>
  gta6save money <saves dir> max              every wallet (and the stash) to its cap
  gta6save export <saves dir> [-o file]       a container's blocks as JSON
  gta6save import <saves dir> <file>          write hand-edited blocks back

Common flags: --slot NAME (a container other than the story save the game opens), --dry-run, --json,
--backup-dir DIR, --data DIR (or GTA6_SAVE_DATA), --force (write a save from another build).
Run "gta6save <command> -h" for a command's flags. Close the game before writing.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "prepare":
		err = cmdPrepare(args)
	case "info":
		err = cmdInfo(args)
	case "missions":
		err = cmdMissions(args)
	case "complete", "skip", "rewind":
		err = cmdStory(cmd, args)
	case "money":
		err = cmdMoney(args)
	case "export":
		err = cmdExport(args)
	case "import":
		err = cmdImport(args)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gta6save:", err)
		os.Exit(1)
	}
}

// common flags
type common struct {
	data, slot, backupDir string
	dryRun, asJSON, force bool
}

func (c *common) add(fs *flag.FlagSet, write bool) {
	fs.StringVar(&c.data, "data", "", "data folder made by prepare (default: $GTA6_SAVE_DATA or the user config dir)")
	fs.StringVar(&c.slot, "slot", "", "container to use (SARC0001, Player...); default: the story save the game opens")
	fs.BoolVar(&c.asJSON, "json", false, "print JSON")
	if write {
		fs.BoolVar(&c.dryRun, "dry-run", false, "show what would change; write nothing")
		fs.StringVar(&c.backupDir, "backup-dir", "", "where the backup zip goes (default: <user config dir>/gta6save/backups)")
		fs.BoolVar(&c.force, "force", false, "write even if the save does not look like build 1.0.2.1 wrote it")
	}
}

// parse lets flags come before, between or after the positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos, fl []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			name := strings.TrimLeft(a, "-")
			if j := strings.IndexByte(name, '='); j >= 0 {
				fl = append(fl, a)
				continue
			}
			f := fs.Lookup(name)
			if f == nil && name != "h" && name != "help" {
				return nil, fmt.Errorf("unknown flag %s", a)
			}
			fl = append(fl, a)
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); f != nil && !(ok && bf.IsBoolFlag()) && i+1 < len(args) {
				fl = append(fl, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(fl); err != nil {
		return nil, err
	}
	return pos, nil
}

func dataDir(c *common) (string, error) {
	if c.data != "" {
		return c.data, nil
	}
	return gamedata.Dir()
}

func loadData(c *common) (*gamedata.Data, error) {
	dir, err := dataDir(c)
	if err != nil {
		return nil, err
	}
	return gamedata.Load(dir)
}

func openFolder(c *common, dir string) (*editor.Folder, error) {
	d, err := loadData(c)
	if err != nil {
		return nil, err
	}
	return editor.Open(dir, d)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func cmdPrepare(args []string) error {
	fs := flag.NewFlagSet("prepare", flag.ExitOnError)
	from := fs.String("from", "", "the upstream editor page (editor.html) you downloaded")
	data := fs.String("data", "", "data folder to write (default: $GTA6_SAVE_DATA or the user config dir)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *from == "" && len(pos) == 1 {
		*from = pos[0]
	}
	if *from == "" {
		return errors.New("give the page: gta6save prepare --from editor.html")
	}
	dir := *data
	if dir == "" {
		if dir, err = gamedata.Dir(); err != nil {
			return err
		}
	}
	m, err := gamedata.Prepare(*from, dir)
	if err != nil {
		return err
	}
	fmt.Printf("Prepared the data for build %s in %s\n(page sha256 %s, %d signer instructions). It stays on this machine.\n", m.Build, dir, m.SHA256[:16], m.Cases)
	return nil
}

func timeStr(t uint32) string { return time.Unix(int64(t), 0).UTC().Format("2006-01-02 15:04:05 UTC") }

func cmdInfo(args []string) error {
	var c common
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	c.add(fs, false)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: gta6save info <saves dir>")
	}
	f, err := openFolder(&c, pos[0])
	if err != nil {
		return err
	}
	story := f.Story()
	g, err := f.Data.Graph()
	if err != nil {
		return err
	}
	type cont struct {
		Name       string  `json:"name"`
		Version    int     `json:"version"`
		Kind       string  `json:"kind"`
		Label      string  `json:"label"`
		Slot       string  `json:"slot"`
		Time       uint32  `json:"time"`
		Completion float32 `json:"completion,omitempty"`
		MenuWord   string  `json:"menuWord,omitempty"`
		Blocks     int     `json:"blocks,omitempty"`
		Opens      bool    `json:"gameOpens,omitempty"`
		Chapter    int     `json:"chapter,omitempty"`
		Where      string  `json:"where,omitempty"`
	}
	var out []cont
	for _, e := range f.Entries {
		x := cont{Name: e.Name, Version: e.V, Kind: e.C.Kind, Label: e.C.Label, Slot: e.C.Slot, Time: e.C.Time()}
		if e.C.Kind == "story" {
			x.Completion, x.MenuWord, x.Blocks, x.Opens = e.C.Completion(), fmt.Sprintf("%08x", e.C.MenuWord()), len(e.C.Jsav.Entries), e == story
			texts := e.Texts()
			if S, err := storyskip.Read(texts); err == nil {
				if ms, err := storyskip.Missions(g, texts); err == nil {
					x.Chapter, x.Where = editor.Where(g, S, editor.FlowRows(g, ms))
				}
			} else {
				x.Where = "story not readable: " + err.Error()
			}
		}
		out = append(out, x)
	}
	warn := f.CheckBuild()
	if c.asJSON {
		return printJSON(map[string]any{"root": f.Root, "containers": out, "buildWarnings": warn})
	}
	fmt.Printf("%s\n\n", f.Root)
	for _, x := range out {
		mark := "  "
		if x.Opens {
			mark = "> "
		}
		fmt.Printf("%s%-26s %-8s v%-5d %-12s %q\n", mark, x.Name, x.Kind, x.Version, x.Slot, x.Label)
		fmt.Printf("    header time %s", timeStr(x.Time))
		if x.Kind == "story" {
			fmt.Printf(", completion %.2f%%, load-menu word %s, %d blocks", x.Completion, x.MenuWord, x.Blocks)
		}
		fmt.Println()
		if x.Where != "" {
			fmt.Printf("    %s\n", x.Where)
		}
	}
	if story != nil {
		fmt.Printf("\n> the game opens %s (the newest header time); edits go there unless --slot says otherwise.\n", story.Short())
	}
	if len(warn) > 0 {
		fmt.Printf("\nThis does not look like a save build %s wrote (an edit may not load; writing needs --force):\n", f.Data.Build.ID)
		for _, w := range warn {
			fmt.Println("  - " + w)
		}
	}
	return nil
}

func storyEntry(f *editor.Folder, slot string) (*editor.Entry, error) {
	e, err := f.Find(slot)
	if err != nil {
		return nil, err
	}
	if e.C.Kind != "story" {
		return nil, fmt.Errorf("%s is a %s container, not a story save", e.Short(), e.C.Kind)
	}
	return e, nil
}

var kindName = map[string]string{"storymission": "story mission", "contactmission": "contact mission", "charactermission": "side job", "flowtask": "task", "hangout": "hangout"}

func cmdMissions(args []string) error {
	var c common
	fs := flag.NewFlagSet("missions", flag.ExitOnError)
	c.add(fs, false)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: gta6save missions <saves dir>")
	}
	f, err := openFolder(&c, pos[0])
	if err != nil {
		return err
	}
	e, err := storyEntry(f, c.slot)
	if err != nil {
		return err
	}
	g, _ := f.Data.Graph()
	texts := e.Texts()
	ms, err := storyskip.Missions(g, texts)
	if err != nil {
		return err
	}
	if c.asJSON {
		return printJSON(ms)
	}
	S, _ := storyskip.Read(texts)
	_, where := editor.Where(g, S, editor.FlowRows(g, ms))
	fmt.Printf("%s %q: %s\n\n", e.Short(), e.C.Label, where)
	ch := -1
	for _, m := range ms {
		if m.Chapter != ch {
			ch = m.Chapter
			title := fmt.Sprintf("Chapter %d", ch)
			if ch >= 1 && ch <= len(g.Chapters) {
				title = g.Chapters[ch-1].Title
			}
			fmt.Printf("%s\n", title)
		}
		t := m.Title
		if editor.Untitled(m) {
			t = "(unnamed " + kindName[m.Kind] + ")"
		}
		var notes []string
		if m.AheadRecord {
			notes = append(notes, "record only")
		}
		if m.SelfStart && m.State != "done" {
			notes = append(notes, "starts by itself")
		}
		if m.State == "not yet" && len(m.Waits) > 0 {
			notes = append(notes, "waits for "+strings.Join(m.Waits, ", "))
		}
		n := ""
		if len(notes) > 0 {
			n = "  [" + strings.Join(notes, "; ") + "]"
		}
		fmt.Printf("  %-9s %-34s %-24s %s%s\n", m.State, t, m.ID, m.Node, n)
	}
	return nil
}

// findOnOffer resolves a mission id, title or node to the on-offer node to complete.
func findOnOffer(ms []storyskip.MissionState, q string) (string, error) {
	s := strings.TrimSpace(q)
	if len(strings.TrimPrefix(strings.ToLower(s), "0x")) == 8 {
		if _, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 32); err == nil {
			return strings.ToUpper(strings.TrimPrefix(strings.ToLower(s), "0x")), nil
		}
	}
	var hits []storyskip.MissionState
	for _, m := range ms {
		if strings.EqualFold(m.ID, s) || strings.EqualFold(m.Title, s) {
			hits = append(hits, m)
		}
	}
	if len(hits) == 0 {
		return "", fmt.Errorf("no mission %q (give a mission id, a title or a node)", q)
	}
	for _, m := range hits {
		if m.State == "on offer" {
			return m.Node, nil
		}
	}
	return "", fmt.Errorf("%s is not on offer in this save (it is %s)", hits[0].Title, hits[0].State)
}

func cmdStory(cmd string, args []string) error {
	var c common
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	c.add(fs, true)
	ending := fs.String("ending", "A", "Protective Custody outcome: A (code 0) or B (code 1)")
	keepAhead := fs.Bool("keep-ahead", false, "keep completion records that are ahead of the story (default: remove them)")
	give := fs.String("give", "auto", "who gets the award cash of the missions passed: jason, lucia, stash, nobody, auto (most room)")
	var code *int
	var passTarget, noEpilogue, noPlace *bool
	if cmd == "complete" {
		code = fs.Int("code", -1, "the result code to deliver (default 0; 1 for ending B of the final mission)")
	}
	if cmd == "skip" {
		passTarget = fs.Bool("pass-target", false, "also deliver the target mission's result (for a mission that starts by itself)")
		noEpilogue = fs.Bool("no-epilogue", false, `for "end": do not pass the last The End of the Road`)
		noPlace = fs.Bool("no-place", false, `for "chapter 2": keep the character and spot the save has (default: Lucia at the chapter's start)`)
	}
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return fmt.Errorf("usage: gta6save %s <saves dir> <target>", cmd)
	}
	if *ending != "A" && *ending != "B" {
		return errors.New("--ending is A or B")
	}
	switch *give {
	case "nobody":
		*give = ""
	case "auto", "jason", "lucia", "stash":
	default:
		return errors.New("--give is jason, lucia, stash, nobody or auto")
	}
	f, err := openFolder(&c, pos[0])
	if err != nil {
		return err
	}
	e, err := storyEntry(f, c.slot)
	if err != nil {
		return err
	}
	g, _ := f.Data.Graph()
	texts := e.Texts()
	o := storyskip.Options{Ending: *ending, DropAhead: !*keepAhead, Place: true}
	var res *storyskip.Result
	switch cmd {
	case "complete":
		ms, err := storyskip.Missions(g, texts)
		if err != nil {
			return err
		}
		node, err := findOnOffer(ms, pos[1])
		if err != nil {
			return err
		}
		k := *code
		if k < 0 {
			k = 0
			if parseHexU(node) == g.FinalMission && *ending == "B" {
				k = 1
			}
		}
		res, err = storyskip.Complete(g, texts, node, k, o)
		if err != nil {
			return err
		}
	case "skip":
		o.PassTarget, o.NoEpilogue, o.Place = *passTarget, *noEpilogue, !*noPlace
		if res, err = storyskip.Skip(g, texts, pos[1], o); err != nil {
			return err
		}
	case "rewind":
		if res, err = storyskip.Rewind(g, texts, pos[1], o); err != nil {
			return err
		}
	}
	ap, err := e.ApplyStory(res, *give)
	if err != nil {
		return err
	}
	if c.asJSON {
		if err := printJSON(map[string]any{"report": res.Report, "blocksChanged": keys(res.Texts), "header": headerOf(e), "cash": ap}); err != nil {
			return err
		}
	} else {
		printReport(e, res, ap)
	}
	return finish(&c, f, e)
}

func parseHexU(s string) uint32 { v, _ := strconv.ParseUint(s, 16, 32); return uint32(v) }

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return sortStrings(out)
}

func sortStrings(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	return s
}

func headerOf(e *editor.Entry) map[string]any {
	h := map[string]any{}
	if e.C.NewLabel != nil {
		h["label"] = *e.C.NewLabel
	}
	if e.C.NewCompletion != nil {
		h["completion"] = *e.C.NewCompletion
	}
	if e.C.NewMenuWord != nil {
		h["menuWord"] = fmt.Sprintf("%08x", *e.C.NewMenuWord)
	}
	return h
}

func printReport(e *editor.Entry, res *storyskip.Result, ap *editor.Applied) {
	R := res.Report
	fmt.Printf("%s %q: %s\n", e.Short(), e.C.Label, R.Target)
	if len(R.Passes) > 0 {
		fmt.Println("\nMissions passed:")
		for _, p := range R.Passes {
			fmt.Printf("  %s %s (code %d)\n", p.Node, p.Title, p.Code)
		}
	}
	fmt.Printf("\nCompletion records: +%d -%d   story %.2f%%, total %.2f%%\n", len(R.CompletionsAdded), len(R.CompletionsRemoved), R.StoryPct, R.TotalPct)
	if len(R.AheadRecords) > 0 {
		fmt.Printf("Records ahead of the story: %s\n", strings.Join(R.AheadRecords, ", "))
	}
	if len(R.OnOffer) > 0 {
		fmt.Println("On offer afterwards:")
		for _, x := range R.OnOffer {
			fmt.Println("  " + x)
		}
	}
	if R.Place != nil {
		switch {
		case R.Place.Error != "":
			fmt.Printf("Who plays: %s\n", R.Place.Error)
		case R.Place.Applied:
			fmt.Printf("Who plays: %s at the chapter's start spot (was %s)\n", R.Place.Who, R.Place.Was.Who)
		default:
			fmt.Printf("Who plays: unchanged (%s); the chapter starts with %s (drop --no-place to switch)\n", R.Place.Was.Who, R.Place.Who)
		}
	}
	if R.Cash > 0 && !R.Rewind {
		switch {
		case ap.CashTo != "":
			fmt.Printf("Award cash: $%.0f added to %s (capped)\n", R.Cash, editor.CashWho[ap.CashTo])
		case ap.CashNoRoom:
			fmt.Printf("Award cash: $%.0f, but this save has no cash items yet, so it is not added\n", R.Cash)
		default:
			fmt.Printf("Award cash: $%.0f not added (--give nobody)\n", R.Cash)
		}
	}
	if ap.Header {
		fmt.Printf("Header: label %q, completion %.2f%%, load-menu word %08x", *e.C.NewLabel, *e.C.NewCompletion, *e.C.NewMenuWord)
		if !ap.MenuKnown {
			fmt.Print(" (the load menu shows the old mission name until the game's first autosave)")
		}
		fmt.Println()
	}
	fmt.Printf("Story blocks changed: %s\n", strings.Join(keys(res.Texts), " "))
	fmt.Println("\nNot written by a skip:")
	for _, s := range R.NotWritten {
		fmt.Println("  - " + s)
	}
}

// finish rebuilds, checks and writes (after a backup), or stops for --dry-run.
func finish(c *common, f *editor.Folder, main *editor.Entry) error {
	if warn := f.CheckBuild(); len(warn) > 0 && !c.force {
		fmt.Fprintln(os.Stderr, "\nThis does not look like a save the game's build "+f.Data.Build.ID+" wrote:")
		for _, w := range warn {
			fmt.Fprintln(os.Stderr, "  - "+w)
		}
		if !c.dryRun {
			return errors.New("not written: an edit of a save from another build may not load. Use --force to write anyway")
		}
	}
	now := time.Now()
	out := os.Stdout
	if c.asJSON {
		out = os.Stderr
	}
	built, err := f.Build(main, now)
	if err != nil {
		return err
	}
	if len(built) == 0 {
		fmt.Fprintln(out, "\nNothing changed.")
		return nil
	}
	for _, b := range built {
		fmt.Fprintf(out, "\nRebuilt and checked %s (%d bytes): it reopens, its sizes and checksums match and it decodes to the edited document.\n", b.E.Short(), len(b.B0))
	}
	if c.dryRun {
		fmt.Fprintln(out, "Dry run: nothing written.")
		return nil
	}
	dir := c.backupDir
	if dir == "" {
		cd, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(cd, "gta6save", "backups")
	}
	p, err := f.Backup(dir, now)
	if err != nil {
		return fmt.Errorf("not written: the backup failed: %w", err)
	}
	fmt.Fprintf(out, "Backup of the folder as it was: %s\n", p)
	if err := f.Write(built); err != nil {
		return err
	}
	for _, b := range built {
		fmt.Fprintf(out, "Written: %s (and read back). ", b.E.Rel)
	}
	if main != nil && main.C.Kind == "story" {
		fmt.Fprintf(out, "\nIt has the newest header time, so the game opens it. Start the game.\n")
	} else {
		fmt.Fprintln(out)
	}
	return nil
}

func money(v string) string {
	neg := strings.HasPrefix(v, "-")
	v = strings.TrimPrefix(v, "-")
	var b strings.Builder
	for i, r := range v {
		if i > 0 && (len(v)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-$" + b.String()
	}
	return "$" + b.String()
}

func cmdMoney(args []string) error {
	var c common
	fs := flag.NewFlagSet("money", flag.ExitOnError)
	c.add(fs, true)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: gta6save money <saves dir> [get | set <who> <amount> | fix <account> | max]")
	}
	f, err := openFolder(&c, pos[0])
	if err != nil {
		return err
	}
	e, err := storyEntry(f, c.slot)
	if err != nil {
		return err
	}
	op := "get"
	if len(pos) > 1 {
		op = pos[1]
	}
	switch op {
	case "get":
		if len(pos) != 2 && len(pos) != 1 {
			return errors.New("usage: gta6save money <saves dir> get")
		}
		return showMoney(e, c.asJSON)
	case "set":
		if len(pos) != 4 {
			return errors.New("usage: gta6save money <saves dir> set <jason|lucia|stash|checking|savings> <amount>")
		}
		who, amount := strings.ToLower(pos[2]), editor.CleanAmount(pos[3])
		if who == "checking" || who == "savings" {
			total, left, err := e.SetAccount(who, amount)
			if err != nil {
				return err
			}
			fmt.Printf("%s: set to %s.", accountName(who), money(total.String()))
			if left.Sign() > 0 {
				fmt.Printf(" %s does not fit in this save's stacks and was left out.", money(left.String()))
			}
			fmt.Println()
		} else {
			all, err := e.CashEntries()
			if err != nil {
				return err
			}
			n := 0
			for _, x := range all {
				if x.Label == who {
					if err := e.SetCash(x, amount); err != nil {
						return err
					}
					n++
					if x.Cap >= 0 && x.Value().Cmp(bigInt(x.Cap)) > 0 {
						fmt.Printf("Note: the game lowers %s to %s when it loads the save.\n", editor.CashWho[who], money(strconv.FormatInt(x.Cap, 10)))
					}
				}
			}
			if n == 0 {
				if editor.CashWho[who] == "" {
					return fmt.Errorf("unknown pocket %q: jason, lucia, stash, checking or savings", who)
				}
				return fmt.Errorf("%s: no stack in this save (an empty wallet has no stack, so it can't be set)", editor.CashWho[who])
			}
			fmt.Printf("%s: %s\n", editor.CashWho[who], money(amount))
		}
	case "fix":
		if len(pos) != 3 {
			return errors.New("usage: gta6save money <saves dir> fix <checking|savings>")
		}
		acc, err := e.Account(pos[2])
		if err != nil {
			return err
		}
		if len(acc.Over) == 0 {
			fmt.Printf("%s: no tier is over its cap; nothing to fix.\n", acc.A.Name)
			return nil
		}
		total, left, err := e.SetAccount(pos[2], acc.Total.String())
		if err != nil {
			return err
		}
		if left.Sign() > 0 {
			fmt.Printf("%s: %s doesn't fit in this save's stacks and was left out.\n", acc.A.Name, money(left.String()))
		} else {
			fmt.Printf("%s: moved the extra into the higher tiers, still %s.\n", acc.A.Name, money(total.String()))
		}
	case "max":
		n, err := e.MaxMoney()
		if err != nil {
			return err
		}
		fmt.Printf("Max money: %d stack(s) set to the game's limits (%s a wallet).\n", n, money(strconv.FormatInt(e.PocketCap(), 10)))
	default:
		return fmt.Errorf("unknown money operation %q (get, set, fix, max)", op)
	}
	return finish(&c, f, e)
}

func accountName(kind string) string {
	for _, a := range editor.Accounts {
		if a.Kind == kind {
			return a.Name
		}
	}
	return kind
}

func showMoney(e *editor.Entry, asJSON bool) error {
	all, err := e.CashEntries()
	if err != nil {
		return err
	}
	type stack struct {
		Who   string `json:"who"`
		Slot  string `json:"slot"`
		Inv   string `json:"inventory"`
		Tier  string `json:"tier,omitempty"`
		Value string `json:"value"`
		Cap   int64  `json:"cap"`
		Over  bool   `json:"over,omitempty"`
	}
	var st []stack
	for _, x := range all {
		s := stack{Who: x.Label, Slot: x.Slot, Inv: x.Inv, Value: x.Value().String(), Cap: x.Cap, Over: x.Cap >= 0 && x.Value().Cmp(bigInt(x.Cap)) > 0}
		for _, a := range editor.Accounts {
			if a.Kind == x.Label && x.Tier >= 0 {
				s.Tier = a.Names[x.Tier]
			}
		}
		st = append(st, s)
	}
	type acct struct {
		Name     string `json:"name"`
		Total    string `json:"total"`
		Room     string `json:"room"`
		Ledger   int    `json:"ledgerEntries"`
		Balance  string `json:"ledgerBalance"`
		Differs  bool   `json:"ledgerDiffers"`
		Overflow bool   `json:"overCap"`
	}
	var accs []acct
	for _, a := range editor.Accounts {
		s, err := e.Account(a.Kind)
		if err != nil {
			return err
		}
		n, _, bal, _ := e.LedgerLast(a.Ledger)
		accs = append(accs, acct{Name: a.Name, Total: s.Total.String(), Room: s.Room.String(), Ledger: n, Balance: bal, Differs: bal != "" && bal != s.Total.String(), Overflow: len(s.Over) > 0})
	}
	if asJSON {
		return printJSON(map[string]any{"stacks": st, "accounts": accs, "walletCap": e.PocketCap()})
	}
	if len(all) == 0 {
		fmt.Println("No cash items in this save yet (they appear once the story gives you money).")
		return nil
	}
	fmt.Printf("%s %q\n\n", e.Short(), e.C.Label)
	for _, who := range []string{"jason", "lucia", "stash"} {
		n := 0
		for _, s := range st {
			if s.Who == who {
				fmt.Printf("  %-22s %14s   at most %s\n", editor.CashWho[who], money(s.Value), money(strconv.FormatInt(s.Cap, 10)))
				n++
			}
		}
		if n == 0 {
			if who == "stash" {
				fmt.Printf("  %-22s none (it's gone after chapter 1)\n", editor.CashWho[who])
			} else {
				fmt.Printf("  %-22s empty (an empty wallet has no stack, so it can't be set)\n", editor.CashWho[who])
			}
		}
	}
	for i, a := range editor.Accounts {
		s := accs[i]
		fmt.Printf("  %-22s %14s", a.Name, money(s.Total))
		var tiers []string
		for _, x := range st {
			if x.Who == a.Kind {
				o := ""
				if x.Over {
					o = " OVER"
				}
				tiers = append(tiers, fmt.Sprintf("%s %s of %s%s", x.Tier, money(x.Value), money(strconv.FormatInt(x.Cap, 10)), o))
			}
		}
		if len(tiers) == 0 {
			fmt.Print("   empty, or not opened yet (it opens in Buck Me, chapter 1)")
		} else {
			fmt.Printf("   %s", strings.Join(tiers, " · "))
		}
		fmt.Println()
		if s.Overflow {
			fmt.Printf("  %22s a tier holds more than its cap: gta6save money <dir> fix %s\n", "", a.Kind)
		}
	}
	for _, x := range st {
		if x.Who == "other" {
			fmt.Printf("  other cash (slot %s, inventory %s): %s\n", x.Slot, x.Inv, money(x.Value))
		}
	}
	return nil
}

func cmdExport(args []string) error {
	var c common
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	c.add(fs, false)
	outp := fs.String("o", "", "file to write (default: stdout)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: gta6save export <saves dir> [--slot NAME] [-o file]")
	}
	f, err := openFolder(&c, pos[0])
	if err != nil {
		return err
	}
	e, err := f.Find(c.slot)
	if err != nil {
		return err
	}
	b, err := e.Export()
	if err != nil {
		return err
	}
	var w io.Writer = os.Stdout
	if *outp != "" {
		if err := os.WriteFile(*outp, b, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Exported %s (%s) to %s\n", e.Short(), e.C.Kind, *outp)
		return nil
	}
	_, err = w.Write(b)
	return err
}

func cmdImport(args []string) error {
	var c common
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	c.add(fs, true)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New("usage: gta6save import <saves dir> <file>")
	}
	file, err := os.ReadFile(pos[1])
	if err != nil {
		return err
	}
	f, err := openFolder(&c, pos[0])
	if err != nil {
		return err
	}
	var head struct {
		Container string `json:"container"`
	}
	_ = json.Unmarshal(file, &head)
	slot := c.slot
	if slot == "" {
		slot = head.Container
	}
	e, err := f.Find(slot)
	if err != nil {
		return err
	}
	ch, err := e.Import(file)
	if err != nil {
		return err
	}
	if len(ch) == 0 {
		fmt.Println("The file has no changes against the save.")
		return nil
	}
	for _, x := range ch {
		n := x.Name
		if n == "" {
			n = x.Hash
		}
		fmt.Printf("Changed: %s (%s), %d -> %d bytes\n", n, x.Hash, x.Before, x.After)
	}
	if e.C.Jsav != nil {
		g, _ := f.Data.Graph()
		texts := e.Texts()
		changed := map[string]string{}
		for _, x := range ch {
			changed[x.Hash] = texts[x.Hash]
		}
		storyBlock := false
		for _, b := range storyskip.BLOCK {
			if _, ok := changed[b.H]; ok {
				storyBlock = true
			}
		}
		if storyBlock {
			orig := map[string]string{}
			for k, je := range e.C.Jsav.Entries {
				orig[savecore.Hex(je.Hash)] = e.Docs[k].Orig
			}
			if bad := storyskip.Verify(g, changed, orig); len(bad) > 0 {
				fmt.Println("Warning: the story blocks do not pass the story skip's own checks:")
				for _, b := range bad {
					fmt.Println("  - " + b)
				}
			}
		}
	}
	return finish(&c, f, e)
}

func bigInt(v int64) *big.Int { return big.NewInt(v) }
