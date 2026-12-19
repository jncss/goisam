package keyenc

import (
	"sync"
	"unicode"
	"unicode/utf8"
)

// Fold simplifica un text perquè es pugui comparar sense distingir majúscules ni
// accents: "Àngels" i "ANGELS" donen "angels", i "Col·legi", "collegi". Treu els
// signes diacrítics dels alfabets llatí, grec i ciríl·lic, i desfà els lligams
// ("Æ" és "ae", i "ß", "ss"). Els altres caràcters, i els bytes que no són UTF-8,
// queden igual.
//
// És el que es desa als camps Text, i per això el resultat no pot canviar mai: un
// índex fet amb una altra versió quedaria malmès.
func Fold(s string) string {
	i := 0
	for i < len(s) && s[i] < utf8.RuneSelf && (s[i] < 'A' || s[i] > 'Z') {
		i++
	}
	if i == len(s) {
		return s
	}
	out := append(make([]byte, 0, len(s)), s[:i]...)
	for i < len(s) {
		c := s[i]
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			out = append(out, c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			out = append(out, c)
		case r >= 0x300 && r <= 0x36F: // signes diacrítics solts
		default:
			// Només els blocs que Unicode ja té complets. En els altres, una
			// versió nova de Go podria saber més minúscules.
			if r < 0x530 || r >= 0x1E00 && r < 0x2000 {
				r = unicode.ToLower(r)
			}
			if to, ok := folds()[r]; ok {
				out = append(out, to...)
			} else {
				out = utf8.AppendRune(out, r)
			}
		}
		i += n
	}
	return string(out)
}

var folds = sync.OnceValue(func() map[rune]string {
	m := map[rune]string{}
	for _, f := range foldTable {
		for _, r := range f.from {
			m[r] = f.to
		}
	}
	return m
})

// foldTable diu en què es converteix cada minúscula. TestFoldIsStable comprova que
// no canviï.
var foldTable = []struct{ to, from string }{
	{"", "·"},
	{"'", "ʼ‘’"},
	{"a", "àáâãäåāăąǎǟǡǻȁȃȧḁạảấầẩẫậắằẳẵặ"},
	{"b", "ḃḅḇ"},
	{"c", "çćĉċčḉ"},
	{"d", "ðďđḋḍḏḑḓ"},
	{"e", "èéêëēĕėęěȅȇȩḕḗḙḛḝẹẻẽếềểễệ"},
	{"f", "ḟ"},
	{"g", "ĝğġģǧǵḡ"},
	{"h", "ĥħȟḣḥḧḩḫẖ"},
	{"i", "ìíîïĩīĭįıǐȉȋḭḯỉị"},
	{"j", "ĵǰ"},
	{"k", "ķĸǩḱḳḵ"},
	{"l", "ĺļľŀłḷḹḻḽ"},
	{"m", "ḿṁṃ"},
	{"n", "ñńņňŉǹṅṇṉṋ"},
	{"o", "òóôõöøōŏőơǒǫǭǿȍȏȫȭȯȱṍṏṑṓọỏốồổỗộớờởỡợ"},
	{"p", "ṕṗ"},
	{"r", "ŕŗřȑȓṙṛṝṟ"},
	{"s", "śŝşšſșṡṣṥṧṩẛ"},
	{"t", "ţťŧțṫṭṯṱẗ"},
	{"u", "ùúûüũūŭůűųưǔǖǘǚǜȕȗṳṵṷṹṻụủứừửữự"},
	{"v", "ṽṿ"},
	{"w", "ŵẁẃẅẇẉẘ"},
	{"x", "ẋẍ"},
	{"y", "ýÿŷȳẏẙỳỵỷỹ"},
	{"z", "źżžẑẓẕ"},
	{"ʒ", "ǯ"},
	{"α", "άἀἁἂἃἄἅἆἇὰάᾀᾁᾂᾃᾄᾅᾆᾇᾰᾱᾲᾳᾴᾶᾷ"},
	{"ε", "έἐἑἒἓἔἕὲέ"},
	{"η", "ήἠἡἢἣἤἥἦἧὴήᾐᾑᾒᾓᾔᾕᾖᾗῂῃῄῆῇ"},
	{"ι", "ΐίϊἰἱἲἳἴἵἶἷὶίιῐῑῒΐῖῗ"},
	{"ο", "όὀὁὂὃὄὅὸό"},
	{"ρ", "ῤῥ"},
	{"σ", "ς"},
	{"υ", "ΰϋύὐὑὒὓὔὕὖὗὺύῠῡῢΰῦῧ"},
	{"ω", "ώὠὡὢὣὤὥὦὧὼώᾠᾡᾢᾣᾤᾥᾦᾧῲῳῴῶῷ"},
	{"а", "ӑӓ"},
	{"г", "ѓ"},
	{"е", "ѐёӗ"},
	{"ж", "ӂӝ"},
	{"з", "ӟ"},
	{"и", "йѝӣӥ"},
	{"к", "ќ"},
	{"о", "ӧ"},
	{"у", "ўӯӱӳ"},
	{"ч", "ӵ"},
	{"ы", "ӹ"},
	{"э", "ӭ"},
	{"і", "ї"},
	{"ѵ", "ѷ"},
	{"ә", "ӛ"},
	{"ө", "ӫ"},
	{"ae", "æǣǽ"},
	{"ij", "ĳ"},
	{"oe", "œ"},
	{"ss", "ß"},
	{"th", "þ"},
}
