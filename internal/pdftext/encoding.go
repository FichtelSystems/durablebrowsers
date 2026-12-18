package pdftext

// The Latin encodings a simple font without a ToUnicode map is read by, and the glyph names its Differences use.

var winAnsi, macRoman [256]rune

const (
	winAnsiHigh  = "€\x00‚ƒ„…†‡ˆ‰Š‹Œ\x00Ž\x00\x00‘’“”•–—˜™š›œ\x00žŸ"
	macRomanHigh = "ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø¿¡¬√ƒ≈∆«»… ÀÃÕŒœ–—“”‘’÷◊ÿŸ⁄€‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔ\x00ÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ"
)

// glyphNames are the names of the characters of both encodings.
var glyphNames = map[string]rune{}

var asciiNames = []string{
	"space", "exclam", "quotedbl", "numbersign", "dollar", "percent", "ampersand", "quotesingle",
	"parenleft", "parenright", "asterisk", "plus", "comma", "hyphen", "period", "slash",
	"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
	"colon", "semicolon", "less", "equal", "greater", "question", "at",
}

var moreNames = map[string]rune{
	"bracketleft": '[', "backslash": '\\', "bracketright": ']', "asciicircum": '^', "underscore": '_', "grave": '`',
	"braceleft": '{', "bar": '|', "braceright": '}', "asciitilde": '~', "quoteright": '’', "quoteleft": '‘',
	"Euro": '€', "quotesinglbase": '‚', "florin": 'ƒ', "quotedblbase": '„', "ellipsis": '…', "dagger": '†',
	"daggerdbl": '‡', "circumflex": 'ˆ', "perthousand": '‰', "Scaron": 'Š', "guilsinglleft": '‹', "OE": 'Œ',
	"Zcaron": 'Ž', "quotedblleft": '“', "quotedblright": '”', "bullet": '•', "endash": '–', "emdash": '—',
	"tilde": '˜', "trademark": '™', "scaron": 'š', "guilsinglright": '›', "oe": 'œ', "zcaron": 'ž',
	"Ydieresis": 'Ÿ', "fi": 'ﬁ', "fl": 'ﬂ', "minus": '−', "nbspace": ' ', "sfthyphen": '­',
	"exclamdown": '¡', "cent": '¢', "sterling": '£', "currency": '¤', "yen": '¥', "brokenbar": '¦',
	"section": '§', "dieresis": '¨', "copyright": '©', "ordfeminine": 'ª', "guillemotleft": '«',
	"logicalnot": '¬', "registered": '®', "macron": '¯', "degree": '°', "plusminus": '±', "twosuperior": '²',
	"threesuperior": '³', "acute": '´', "mu": 'µ', "paragraph": '¶', "periodcentered": '·', "cedilla": '¸',
	"onesuperior": '¹', "ordmasculine": 'º', "guillemotright": '»', "onequarter": '¼', "onehalf": '½',
	"threequarters": '¾', "questiondown": '¿', "AE": 'Æ', "Eth": 'Ð', "multiply": '×', "Oslash": 'Ø',
	"Thorn": 'Þ', "germandbls": 'ß', "ae": 'æ', "eth": 'ð', "divide": '÷', "oslash": 'ø', "thorn": 'þ',
	"dotlessi": 'ı',
}

// Latin-1's letters with a mark: the letter, then the mark's name.
var marked = []struct {
	base, mark string
	upper      rune
}{
	{"A", "grave", 'À'}, {"A", "acute", 'Á'}, {"A", "circumflex", 'Â'}, {"A", "tilde", 'Ã'}, {"A", "dieresis", 'Ä'}, {"A", "ring", 'Å'},
	{"C", "cedilla", 'Ç'}, {"E", "grave", 'È'}, {"E", "acute", 'É'}, {"E", "circumflex", 'Ê'}, {"E", "dieresis", 'Ë'},
	{"I", "grave", 'Ì'}, {"I", "acute", 'Í'}, {"I", "circumflex", 'Î'}, {"I", "dieresis", 'Ï'}, {"N", "tilde", 'Ñ'},
	{"O", "grave", 'Ò'}, {"O", "acute", 'Ó'}, {"O", "circumflex", 'Ô'}, {"O", "tilde", 'Õ'}, {"O", "dieresis", 'Ö'},
	{"U", "grave", 'Ù'}, {"U", "acute", 'Ú'}, {"U", "circumflex", 'Û'}, {"U", "dieresis", 'Ü'}, {"Y", "acute", 'Ý'},
}

func init() {
	for c := 0x20; c < 0x7f; c++ {
		winAnsi[c], macRoman[c] = rune(c), rune(c)
	}
	for c := 0xa0; c <= 0xff; c++ {
		winAnsi[c] = rune(c)
	}
	for i, r := range []rune(winAnsiHigh) {
		winAnsi[0x80+i] = r
	}
	for i, r := range []rune(macRomanHigh) {
		macRoman[0x80+i] = r
	}
	winAnsi['\t'], winAnsi['\n'], winAnsi['\r'] = ' ', ' ', ' '
	for i, n := range asciiNames {
		r := rune(' ' + i)
		if i >= 16 {
			r = rune('0' + i - 16)
		}
		if i >= 26 {
			r = rune(':' + i - 26)
		}
		glyphNames[n] = r
	}
	for c := 'A'; c <= 'Z'; c++ {
		glyphNames[string(c)] = c
		glyphNames[string(c+32)] = c + 32
	}
	for n, r := range moreNames {
		glyphNames[n] = r
	}
	for _, m := range marked {
		glyphNames[m.base+m.mark] = m.upper
		glyphNames[string(m.base[0]+32)+m.mark] = m.upper + 32
	}
	glyphNames["ydieresis"] = 'ÿ'
}
