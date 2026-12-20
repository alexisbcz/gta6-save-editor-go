package editor

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
)

// Money, as the upstream page's Money tab: every amount is one or more stacks of the cash item in Inventory_2, and the
// stack's item slot caps it (cashslots.json). Pocket cash and Jason's home stash are one stack each; BuckMe checking
// and Family Savings are one stack per tier, filled in tier order, the account being their sum. Stats_2 keeps a copy
// of each amount (moved only when it equals the old amount); ScriptBankLedger is the accounts' history.

const (
	cashItem      = 0x7c407083
	walletSlot    = "f8248dc6"
	homeStashGUID = "8395326936396603326"
	ledgerMax     = 100
)

// Account is BuckMe checking or Family Savings.
type Account struct {
	Kind   string
	Name   string
	Ledger string
	Stat   uint32
	Tiers  []string
	Names  []string
}

var Accounts = []Account{
	{"checking", "BuckMe checking", "1e1e8a08", 0xf910bc27, []string{"006854cf", "81cc2559", "9e5f7b71", "33aff5cf"}, []string{"Standard", "Silver", "Gold", "Black"}},
	{"savings", "Family Savings", "f4a14422", 0x76ec53b8, []string{"937a1270", "788d0627", "a4373f43", "8d339a67", "3afc3978"}, []string{"goal $5,000", "goal $100,000", "goal $500,000", "goal $1,000,000", "goal $2,000,000"}},
}

// CashWho names the pockets.
var CashWho = map[string]string{"jason": "Jason's wallet", "lucia": "Lucia's wallet", "stash": "Jason's home stash"}

// Cash is one cash stack.
type Cash struct {
	doc      *jsonx.Doc
	n        *jsonx.Node
	Inv      string
	Slot     string
	GUID     string
	Cap      int64
	Label    string // jason, lucia, stash, checking, savings, other
	Tier     int
	stat     uint32
	scope    uint32
	hasScope bool
}

// Value is the stack's amount.
func (c *Cash) Value() *big.Int {
	v, _ := new(big.Int).SetString(c.doc.Literal(c.n), 10)
	return orZero(v)
}

func orZero(v *big.Int) *big.Int {
	if v == nil {
		return new(big.Int)
	}
	return v
}

func jsNumber(lit string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(lit), 64)
	if err != nil {
		if v, ok := new(big.Int).SetString(strings.TrimSpace(lit), 0); ok {
			f, _ = new(big.Float).SetInt(v).Float64()
			return f
		}
		return math.NaN()
	}
	return f
}

func hx(v uint32) string { return savecore.Hex(v) }

// blockRoot is the node holding the block's struct, its path from the root, and that struct's name.
func (e *Entry) blockRoot(k int) (*jsonx.Node, []string, string, error) {
	root, err := e.Docs[k].Root()
	if err != nil {
		return nil, nil, "", err
	}
	if root.T != 'o' || len(root.Vals) == 0 || root.Vals[0].T != 'o' || len(root.Vals[0].Vals) == 0 {
		return nil, nil, "", errors.New("the block has an unexpected shape")
	}
	n := root.Vals[0].Vals[0]
	path := []string{root.Keys[0], root.Vals[0].Keys[0]}
	if x := n.Get("$0x45a134ec"); x != nil {
		n, path = x, append(path, "$0x45a134ec")
	}
	return n, path, e.d.Schema.B[savecore.Hex(e.C.Jsav.Entries[k].Hash)], nil
}

func (e *Entry) capOf(slot string) int64 {
	if v, ok := e.d.CashSlots[slot]; ok {
		return int64(v)
	}
	return -1
}

// PocketCap is the most a wallet holds.
func (e *Entry) PocketCap() int64 {
	if v, ok := e.d.CashSlots[walletSlot]; ok {
		return int64(v)
	}
	return 20000
}

// CashEntries lists every cash stack of the story save.
func (e *Entry) CashEntries() ([]*Cash, error) {
	k := e.BlockIndex("Inventory_2")
	if k < 0 {
		return nil, nil
	}
	doc := e.Docs[k]
	node, _, _, err := e.blockRoot(k)
	if err != nil {
		return nil, err
	}
	invs := node.Get("$0x789bdd41")
	var out []*Cash
	if invs == nil {
		return out, nil
	}
	for _, inv := range invs.Items {
		idn := inv.Get("$0x3e226822")
		if idn == nil {
			return nil, errors.New("an inventory has no id")
		}
		iv, ok := new(big.Int).SetString(doc.Literal(idn), 10)
		if !ok {
			return nil, errors.New("an inventory id is not a whole number")
		}
		id := hx(uint32(new(big.Int).And(iv, big.NewInt(0xffffffff)).Uint64()))
		for j := range inv.Keys {
			sec := inv.Vals[j]
			if sec.T != 'o' {
				continue
			}
			col := func(h string) []*jsonx.Node {
				if n := sec.Get(h).Get("$data"); n != nil {
					return n.Items
				}
				return nil
			}
			item, cat, qty, guid := col("$0xbe8e255c"), col("$0x12ae4287"), col("$0xe3fead7a"), col("$0xb4bfeab1")
			for i, n := range item {
				if jsonx.ToUint32(jsNumber(doc.Literal(n))) != cashItem || i >= len(cat) || i >= len(qty) {
					continue
				}
				slot := hx(jsonx.ToUint32(jsNumber(doc.Literal(cat[i]))))
				g := ""
				if i < len(guid) {
					g = doc.Literal(guid[i])
				}
				c := &Cash{doc: doc, n: qty[i], Inv: id, Slot: slot, GUID: g, Cap: e.capOf(slot), Label: "other", Tier: -1}
				if slot == walletSlot {
					switch {
					case id == "c0000003":
						c.Label, c.stat, c.scope, c.hasScope = "jason", 0x6cd9e9f2, 0x25350e5c, true
					case g == homeStashGUID:
						c.Label, c.stat = "stash", 0xb2b08393
					default:
						c.Label, c.stat, c.scope, c.hasScope = "lucia", 0x6cd9e9f2, 0xb3634b85, true
					}
				} else {
				acc:
					for _, A := range Accounts {
						for t, s := range A.Tiers {
							if s == slot {
								c.Label, c.Tier = A.Kind, t
								break acc
							}
						}
					}
				}
				out = append(out, c)
			}
		}
	}
	return out, nil
}

type uiStat struct {
	a, b, c uint32
	hasA    bool
	hasB    bool
	hasC    bool
	n       *jsonx.Node
}

// uiStatRows is the page's statRows: (metric, subject, scope) indexes into three name tables, one value list per type.
func (e *Entry) uiStatRows(k int) ([]uiStat, error) {
	doc := e.Docs[k]
	root, _, _, err := e.blockRoot(k)
	if err != nil {
		return nil, err
	}
	tbl := func(key string) []uint32 {
		var out []uint32
		if n := root.Get(key).Get("$data"); n != nil {
			for _, x := range n.Items {
				out = append(out, jsonx.ToUint32(jsNumber(doc.Literal(x))))
			}
		}
		return out
	}
	A, B, C := tbl("$0x50983a95"), tbl("$0x592f1d24"), tbl("$0xe93457ea")
	pick := func(t []uint32, n *jsonx.Node) (uint32, bool) {
		if n == nil {
			return 0, false
		}
		f := jsNumber(doc.Literal(n))
		if f >= 0 && f == math.Trunc(f) && int(f) < len(t) {
			return t[int(f)], true
		}
		return 0, false
	}
	var rows []uiStat
	for j := range root.Keys {
		sec := root.Vals[j]
		if sec.T != 'o' || sec.Get("$0x92f37a48") == nil {
			continue
		}
		ia, ib, is := sec.Get("$0x92f37a48").Get("$data"), sec.Get("$0x4d20ff5b").Get("$data"), sec.Get("$0x46be9d78").Get("$data")
		vals := sec.Get("$0x450ce2f0")
		if vals != nil && vals.T == 'o' {
			vals = vals.Get("$data")
		}
		if ia == nil || vals == nil {
			continue
		}
		for i, x := range ia.Items {
			r := uiStat{}
			r.a, r.hasA = pick(A, x)
			if ib != nil && i < len(ib.Items) {
				r.b, r.hasB = pick(B, ib.Items[i])
			}
			if is != nil && i < len(is.Items) {
				r.c, r.hasC = pick(C, is.Items[i])
			}
			if i < len(vals.Items) {
				r.n = vals.Items[i]
			}
			rows = append(rows, r)
		}
	}
	return rows, nil
}

// moveStat moves the stat copy of an amount: rows of metric stat (at scope, if given) that still hold old.
func (e *Entry) moveStat(stat uint32, scope uint32, hasScope bool, old, lit string) error {
	sk := e.BlockIndex("Stats_2")
	if sk < 0 {
		return nil
	}
	rows, err := e.uiStatRows(sk)
	if err != nil {
		return err
	}
	d := e.Docs[sk]
	for _, r := range rows {
		if r.hasA && r.a == stat && (!r.hasB || r.b == 0) && (!hasScope || (r.hasC && r.c == scope)) && r.n != nil && d.Literal(r.n) == old {
			d.Set(r.n, lit)
		}
	}
	return nil
}

var (
	reWhole = regexp.MustCompile(`^-?\d+$`)
	reHex   = regexp.MustCompile(`^(?i)0x[0-9a-f]+$`)
)

// wholeLiteral is the page's numLiteral for an integer field: a whole number or 0x hex, in range.
func wholeLiteral(typed string, lo, hi *big.Int) (string, error) {
	t := strings.TrimSpace(typed)
	if !reWhole.MatchString(t) && !reHex.MatchString(t) {
		return "", errors.New("whole number (or 0x hex)")
	}
	v, ok := new(big.Int).SetString(t, 0)
	if reWhole.MatchString(t) {
		v, ok = new(big.Int).SetString(t, 10)
	}
	if !ok {
		return "", errors.New("whole number (or 0x hex)")
	}
	if v.Cmp(lo) < 0 || v.Cmp(hi) > 0 {
		return "", fmt.Errorf("out of range %s…%s", lo, hi)
	}
	return v.String(), nil
}

var (
	i64lo = new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 63))
	i64hi = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 63), big.NewInt(1))
	s32lo = big.NewInt(-(1 << 31))
	s32hi = big.NewInt(1<<31 - 1)
)

// CleanAmount takes "$20,000" or "20 000" the way the page's inputs do.
func CleanAmount(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '$' || r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u00a0' {
			return -1
		}
		return r
	}, s)
}

// SetCash sets one stack and moves its stat copy.
func (e *Entry) SetCash(c *Cash, v string) error {
	old := c.doc.Literal(c.n)
	lit, err := wholeLiteral(v, i64lo, i64hi)
	if err != nil {
		return err
	}
	c.doc.Set(c.n, lit)
	if c.stat != 0 {
		return e.moveStat(c.stat, c.scope, c.hasScope, old, lit)
	}
	return nil
}

// AccountState is an account's stacks and sums.
type AccountState struct {
	A      Account
	Stacks []*Cash
	Total  *big.Int
	Room   *big.Int
	Over   []*Cash
}

// Account reads one account.
func (e *Entry) Account(kind string) (*AccountState, error) {
	all, err := e.CashEntries()
	if err != nil {
		return nil, err
	}
	var A Account
	for _, a := range Accounts {
		if a.Kind == kind {
			A = a
		}
	}
	if A.Kind == "" {
		return nil, fmt.Errorf("no account %q (checking or savings)", kind)
	}
	st := &AccountState{A: A, Total: new(big.Int), Room: new(big.Int)}
	for _, c := range all {
		if c.Label == kind {
			st.Stacks = append(st.Stacks, c)
		}
	}
	sort.SliceStable(st.Stacks, func(i, j int) bool { return st.Stacks[i].Tier < st.Stacks[j].Tier })
	for _, c := range st.Stacks {
		st.Total.Add(st.Total, c.Value())
		st.Room.Add(st.Room, big.NewInt(c.Cap))
		if c.Cap >= 0 && c.Value().Cmp(big.NewInt(c.Cap)) > 0 {
			st.Over = append(st.Over, c)
		}
	}
	return st, nil
}

// SetAccount sets an account's total: fills its tier stacks in order, each up to its cap. It never adds a stack, so
// the most it can hold is the caps of the stacks this save has; the rest is returned as left. It moves the stat copy
// and adds one ledger entry for the difference.
func (e *Entry) SetAccount(kind, v string) (total, left *big.Int, err error) {
	acc, err := e.Account(kind)
	if err != nil {
		return nil, nil, err
	}
	if len(acc.Stacks) == 0 {
		return nil, nil, fmt.Errorf("this save has no %s stack to put it in", acc.A.Name)
	}
	lit, err := wholeLiteral(v, i64lo, i64hi)
	if err != nil {
		return nil, nil, err
	}
	want, _ := new(big.Int).SetString(lit, 10)
	if want.Sign() < 0 {
		return nil, nil, errors.New("the amount is below 0")
	}
	left = new(big.Int).Set(want)
	for _, c := range acc.Stacks {
		cp := big.NewInt(c.Cap)
		put := new(big.Int).Set(cp)
		if left.Cmp(cp) < 0 {
			put.Set(left)
		}
		left.Sub(left, put)
		c.doc.Set(c.n, put.String())
	}
	total = new(big.Int).Sub(want, left)
	if total.Cmp(acc.Total) != 0 {
		if err := e.moveStat(acc.A.Stat, 0, false, acc.Total.String(), total.String()); err != nil {
			return nil, nil, err
		}
		if k := e.BlockIndex("ScriptBankLedger"); k >= 0 {
			if err := e.addLedgerEntry(k, acc.A.Ledger, new(big.Int).Sub(total, acc.Total), total); err != nil {
				return nil, nil, err
			}
		}
	}
	return total, left, nil
}

// uiJoaat is the page's joaat: bytes as signed, no lowercasing.
func uiJoaat(s string) uint32 { return savecore.JoaatAll([]byte(s)) }

func walk(n *jsonx.Node, path []string) *jsonx.Node {
	for _, p := range path {
		n = n.Get(p)
		if n == nil {
			return nil
		}
	}
	return n
}

// addLedgerEntry appends {sequence, inventory, Delta, Balance} to a ledger list; the list keeps at most 100 entries.
func (e *Entry) addLedgerEntry(k int, h string, amount, balance *big.Int) error {
	const delta, entryID, entryInv = "$0xa662d8be", "$0x9d8e7980", "$0x6d0bd92f"
	bal := "$0x" + hx(uiJoaat("Balance"))
	_, path, sn, err := e.blockRoot(k)
	if err != nil {
		return err
	}
	return e.Docs[k].Splice(func(text string, root *jsonx.Node) (string, error) {
		lists := walk(root, path)
		arr := lists.Get("$0x" + h)
		if arr == nil || arr.T != 'a' {
			return "", fmt.Errorf("the bank ledger has no list %s", h)
		}
		items := arr.Items
		var last *jsonx.Node
		if len(items) > 0 {
			last = items[len(items)-1]
		}
		lit := func(n *jsonx.Node) string { return text[n.S:n.E] }
		big0 := func(s string) *big.Int { v, _ := new(big.Int).SetString(s, 10); return orZero(v) }
		seq := new(big.Int)
		for _, l := range lists.Vals {
			if l.T != 'a' {
				continue
			}
			for _, x := range l.Items {
				if s := x.Get(entryID); s != nil && big0(lit(s)).Cmp(seq) > 0 {
					seq = big0(lit(s))
				}
			}
		}
		m, ok := e.d.Schema.Member(sn, "$0x"+h)
		if !ok || m.Extra == nil || m.Extra.K != jsonx.Arr || len(m.Extra.A) < 4 || m.Extra.A[3].K != jsonx.Str {
			return "", errors.New("the schema has no ledger entry type")
		}
		entry := e.d.Schema.StructDefault(m.Extra.A[3].S, false, 0)
		o, err := jsonx.ParseSpans(entry)
		if err != nil {
			return "", err
		}
		prev := new(big.Int)
		if last != nil && last.Get(bal) != nil {
			prev = big0(lit(last.Get(bal)))
		}
		b := balance
		if b == nil {
			b = new(big.Int).Add(prev, amount)
		}
		balLit, err := wholeLiteral(b.String(), s32lo, s32hi)
		if err != nil {
			return "", err
		}
		inv := "3221225474"
		if last != nil && last.Get(entryInv) != nil && big0(lit(last.Get(entryInv))).Sign() != 0 {
			inv = lit(last.Get(entryInv))
		}
		type rep struct {
			n *jsonx.Node
			v string
		}
		var reps []rep
		for _, r := range []rep{{o.Get(entryID), new(big.Int).Add(seq, big.NewInt(1)).String()}, {o.Get(entryInv), inv}, {o.Get(delta), amount.String()}, {o.Get(bal), balLit}} {
			if r.n != nil {
				reps = append(reps, r)
			}
		}
		sort.SliceStable(reps, func(i, j int) bool { return reps[i].n.S > reps[j].n.S })
		for _, r := range reps {
			entry = entry[:r.n.S] + r.v + entry[r.n.E:]
		}
		at := arr.E - 1
		add := entry
		if len(items) > 0 {
			add = "," + entry
		}
		if len(items) >= ledgerMax {
			return text[:items[0].S] + text[items[1].S:at] + add + text[at:], nil
		}
		return text[:at] + add + text[at:], nil
	})
}

// LedgerLast is the last entry of a ledger list: its count, Delta and Balance literals.
func (e *Entry) LedgerLast(h string) (n int, delta, balance string, ok bool) {
	k := e.BlockIndex("ScriptBankLedger")
	if k < 0 {
		return 0, "", "", false
	}
	node, _, _, err := e.blockRoot(k)
	if err != nil {
		return 0, "", "", false
	}
	l := node.Get("$0x" + h)
	if l == nil || l.T != 'a' {
		return 0, "", "", false
	}
	if len(l.Items) == 0 {
		return 0, "", "", true
	}
	last := l.Items[len(l.Items)-1]
	if x := last.Get("$0xa662d8be"); x != nil {
		delta = e.Docs[k].Literal(x)
	}
	if x := last.Get("$0x" + hx(uiJoaat("Balance"))); x != nil {
		balance = e.Docs[k].Literal(x)
	}
	return len(l.Items), delta, balance, true
}

// MaxMoney is the page's quick change: every pocket stack to its cap.
func (e *Entry) MaxMoney() (int, error) {
	all, err := e.CashEntries()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range all {
		if CashWho[c.Label] == "" {
			continue
		}
		if err := e.SetCash(c, strconv.FormatInt(c.Cap, 10)); err != nil {
			return n, err
		}
		n++
	}
	if n == 0 {
		return 0, errors.New("this save has no cash items yet: the prologue hands them out as it is played, and a story skip does not")
	}
	return n, nil
}
