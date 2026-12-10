// Package unicodetest is invented people whose names are hard on text
// handling, for tests: every name is made up (or a language's own placeholder
// name, its John Doe), and every address is on a reserved .example domain, so
// no test names or mails a real person. Imported only by tests.
//
// Each name stresses something a byte or rune count, a naive decode or a
// comma split gets wrong; Stress says what. The set follows the person-name
// cases of Unicode's CLDR (UTS #35 part 8) and the usual i18n test corpora:
// stacked and decomposed diacritics, letters with no decomposition, case
// folding that changes length, right-to-left scripts with their vowel marks,
// conjuncts, wide and astral-plane CJK, joined emoji, and punctuation that
// address syntax treats as special.
package unicodetest

// Person is one invented correspondent.
type Person struct {
	Name   string
	Email  string
	Stress string
}

// Address is p as a person types it: Name <email>.
func (p Person) Address() string {
	return p.Name + " <" + p.Email + ">"
}

// Zuzic is the case that started this: a Croatian surname whose letters are
// all outside ASCII and Latin-1, so its header arrives encoded -- in UTF-8 or
// ISO-8859-2 -- and Đ has no decomposition to fall back on.
var Zuzic = Person{
	Name:   "Đurđica Žužić",
	Email:  "durdica@zuzic.example",
	Stress: "Croatian: č ć đ š ž, Đ with no decomposition, ISO-8859-2 mail",
}

// ZuzicDecomposed is Zuzic's surname written with combining carons and acute
// (NFD), as macOS file names and some clients produce it: the same text to a
// reader, more runes and bytes, and a cut between a letter and its mark shows
// a bare letter and a stray accent.
var ZuzicDecomposed = Person{
	Name:   "Đurđica Žužić",
	Email:  "durdica.nfd@zuzic.example",
	Stress: "decomposed (NFD) diacritics: combining marks after their letters",
}

// People is the whole set, Zuzic first.
var People = []Person{
	Zuzic,
	ZuzicDecomposed,
	{"Phạm Thị Ngọc Hưởng", "huong@viet.example", "Vietnamese: two diacritics stacked on one letter (ạ ọ ở)"},
	{"Łucja Szczęśniak-Wróbel", "lucja@pl.example", "Polish: Ł with no decomposition, ogonek, hyphenated surname"},
	{"Işıl Çağlayan", "isil@tr.example", "Turkish: dotless ı and dotted İ, where case folding is not ASCII's"},
	{"Jürgen Weiß-Straßmann", "juergen@de.example", "German: ß, whose upper case SS is longer"},
	{"Þórdís Guðrún Ævarsdóttir", "thordis@is.example", "Icelandic: þ, ð and æ"},
	{"Ευαγγελία Σπυροπούλου", "evangelia@gr.example", "Greek: tonos, and final ς against medial σ"},
	{"Ксения Шемякина-Ёлкина", "ksenia@ru.example", "Russian: Cyrillic, ё"},
	{"שׁוֹשַׁנָּה בֶּן־דָּוִד", "shoshana@il.example", "Hebrew: right to left, vowel points and dagesh (combining), maqaf"},
	{"سَلْمَى عَبْد اللَّطِيف", "salma@ar.example", "Arabic: right to left, joined letters, harakat and shadda"},
	{"अनुष्का क्षत्रिय", "anushka@in.example", "Hindi: Devanagari conjuncts and vowel signs, cells unlike runes"},
	{"สมศรี ใจดี", "somsri@th.example", "Thai: the placeholder name; marks above and below, no case"},
	{"山田 花子", "hanako@jp.example", "Japanese: the placeholder name; every character two cells wide"},
	{"홍길동", "gildong@kr.example", "Korean: the placeholder name; Hangul syllables, two cells each"},
	{"𠮷田 太郎", "taro@jp.example", "Japanese: 𠮷 is outside the BMP (four UTF-8 bytes, a surrogate pair in UTF-16)"},
	{"张三", "zhangsan@cn.example", "Chinese: the placeholder name; wide, and no space between the names"},
	{"Zoë Ñúñez 👩‍💻", "zoe@es.example", "an emoji joined by U+200D: three runes, one character, two cells"},
	{"Siobhán O'Connor-Ní Bhriain", "siobhan@ie.example", "Irish: apostrophe and hyphen, both legal in a bare address phrase"},
}

// Specials are names that address syntax treats as special: a comma, which
// separates addresses, and quotes, which must be escaped inside a quoted
// name. Each must survive a round trip as one recipient.
var Specials = []Person{
	{"Žužić, Đurđica", "durdica.comma@zuzic.example", "a comma inside the name, as a surname-first directory writes it"},
	{`Ana "Ani" Ćosić`, "ana@zuzic.example", "quotes inside the name"},
}
