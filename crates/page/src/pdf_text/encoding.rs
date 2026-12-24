//! The Latin encodings that a font without a map is read by, and the names of their glyphs.

pub(super) type Encoding = [Option<char>; 256];

/// 0x80 to 0x9f; a space is a code without a character.
const WIN_ANSI: &str = "€ ‚ƒ„…†‡ˆ‰Š‹Œ Ž  ‘’“”•–—˜™š›œ žŸ";
/// 0x80 to 0xff.
const MAC_ROMAN: &str = "ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø\
                         ¿¡¬√ƒ≈∆«»…\u{a0}ÀÃÕŒœ–—“”‘’÷◊ÿŸ⁄€‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔ ÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ";

const ASCII: &str = "space exclam quotedbl numbersign dollar percent ampersand quotesingle parenleft \
                     parenright asterisk plus comma hyphen period slash zero one two three four five \
                     six seven eight nine colon semicolon less equal greater question at";

const NAMES: &[(&str, char)] = &[
    ("bracketleft", '['),
    ("backslash", '\\'),
    ("bracketright", ']'),
    ("asciicircum", '^'),
    ("underscore", '_'),
    ("grave", '`'),
    ("braceleft", '{'),
    ("bar", '|'),
    ("braceright", '}'),
    ("asciitilde", '~'),
    ("quoteright", '’'),
    ("quoteleft", '‘'),
    ("Euro", '€'),
    ("quotesinglbase", '‚'),
    ("florin", 'ƒ'),
    ("quotedblbase", '„'),
    ("ellipsis", '…'),
    ("dagger", '†'),
    ("daggerdbl", '‡'),
    ("circumflex", 'ˆ'),
    ("perthousand", '‰'),
    ("Scaron", 'Š'),
    ("guilsinglleft", '‹'),
    ("OE", 'Œ'),
    ("Zcaron", 'Ž'),
    ("quotedblleft", '“'),
    ("quotedblright", '”'),
    ("bullet", '•'),
    ("endash", '–'),
    ("emdash", '—'),
    ("tilde", '˜'),
    ("trademark", '™'),
    ("scaron", 'š'),
    ("guilsinglright", '›'),
    ("oe", 'œ'),
    ("zcaron", 'ž'),
    ("Ydieresis", 'Ÿ'),
    ("ydieresis", 'ÿ'),
    ("fi", 'ﬁ'),
    ("fl", 'ﬂ'),
    ("minus", '−'),
    ("nbspace", '\u{a0}'),
    ("sfthyphen", '\u{ad}'),
    ("exclamdown", '¡'),
    ("cent", '¢'),
    ("sterling", '£'),
    ("currency", '¤'),
    ("yen", '¥'),
    ("brokenbar", '¦'),
    ("section", '§'),
    ("dieresis", '¨'),
    ("copyright", '©'),
    ("ordfeminine", 'ª'),
    ("guillemotleft", '«'),
    ("logicalnot", '¬'),
    ("registered", '®'),
    ("macron", '¯'),
    ("degree", '°'),
    ("plusminus", '±'),
    ("twosuperior", '²'),
    ("threesuperior", '³'),
    ("acute", '´'),
    ("mu", 'µ'),
    ("paragraph", '¶'),
    ("periodcentered", '·'),
    ("cedilla", '¸'),
    ("onesuperior", '¹'),
    ("ordmasculine", 'º'),
    ("guillemotright", '»'),
    ("onequarter", '¼'),
    ("onehalf", '½'),
    ("threequarters", '¾'),
    ("questiondown", '¿'),
    ("AE", 'Æ'),
    ("Eth", 'Ð'),
    ("multiply", '×'),
    ("Oslash", 'Ø'),
    ("Thorn", 'Þ'),
    ("germandbls", 'ß'),
    ("ae", 'æ'),
    ("eth", 'ð'),
    ("divide", '÷'),
    ("oslash", 'ø'),
    ("thorn", 'þ'),
    ("dotlessi", 'ı'),
];

/// Letters with a mark, from À on, as a letter and the mark's name; the small ones are 32 further.
const MARKED: &[(&str, char)] = &[
    ("Agrave", 'À'),
    ("Aacute", 'Á'),
    ("Acircumflex", 'Â'),
    ("Atilde", 'Ã'),
    ("Adieresis", 'Ä'),
    ("Aring", 'Å'),
    ("Ccedilla", 'Ç'),
    ("Egrave", 'È'),
    ("Eacute", 'É'),
    ("Ecircumflex", 'Ê'),
    ("Edieresis", 'Ë'),
    ("Igrave", 'Ì'),
    ("Iacute", 'Í'),
    ("Icircumflex", 'Î'),
    ("Idieresis", 'Ï'),
    ("Ntilde", 'Ñ'),
    ("Ograve", 'Ò'),
    ("Oacute", 'Ó'),
    ("Ocircumflex", 'Ô'),
    ("Otilde", 'Õ'),
    ("Odieresis", 'Ö'),
    ("Ugrave", 'Ù'),
    ("Uacute", 'Ú'),
    ("Ucircumflex", 'Û'),
    ("Udieresis", 'Ü'),
    ("Yacute", 'Ý'),
];

fn latin(first: usize, high: &str) -> Encoding {
    let mut encoding = [None; 256];
    for (code, place) in encoding.iter_mut().enumerate() {
        if (0x20..0x7f).contains(&code) || code >= 0xa0 {
            *place = char::from_u32(code as u32);
        }
    }
    for (place, c) in encoding[first..].iter_mut().zip(high.chars()) {
        *place = Some(c).filter(|c| *c != ' ');
    }
    encoding
}

pub(super) fn win_ansi() -> Encoding {
    let mut encoding = latin(0x80, WIN_ANSI);
    for blank in ['\t', '\n', '\r'] {
        encoding[blank as usize] = Some(' ');
    }
    encoding
}

pub(super) fn mac_roman() -> Encoding {
    latin(0x80, MAC_ROMAN)
}

/// The character that a glyph's name stands for: a name of the Latin encodings, `uniXXXX` or `uXXXXX`.
pub(super) fn glyph(name: &str) -> Option<char> {
    // `a.alt` is an `a`; a name that begins with a dot is none.
    let name = match name.split_once('.') {
        Some(("", _)) => return None,
        Some((base, _)) => base,
        None => name,
    };
    let mut letters = name.chars();
    if let (Some(letter), None) = (letters.next(), letters.next())
        && letter.is_ascii_alphabetic()
    {
        return Some(letter);
    }
    if let Some(at) = ASCII.split_whitespace().position(|n| n == name) {
        return char::from_u32(0x20 + at as u32);
    }
    if let Some((_, c)) = NAMES.iter().find(|(n, _)| *n == name) {
        return Some(*c);
    }
    for (marked, c) in MARKED {
        if *marked == name {
            return Some(*c);
        }
        if marked[1..] == *name.get(1..).unwrap_or_default()
            && name.starts_with(marked[..1].to_ascii_lowercase().as_str())
        {
            return char::from_u32(*c as u32 + 32);
        }
    }
    let hex = match name.strip_prefix("uni") {
        Some(hex) => hex.get(..4)?,
        None => name
            .strip_prefix('u')
            .filter(|h| (4..=6).contains(&h.len()))?,
    };
    char::from_u32(u32::from_str_radix(hex, 16).ok()?)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn codes_and_glyphs_are_characters() {
        let (win, mac) = (win_ansi(), mac_roman());
        assert_eq!((win[0x80], win[0x81]), (Some('€'), None));
        assert_eq!((win[0x9f], win[0xfc]), (Some('Ÿ'), Some('ü')));
        assert_eq!((mac[0x80], mac[0xca]), (Some('Ä'), Some('\u{a0}')));
        assert_eq!((mac[0xf0], mac[0xff]), (None, Some('ˇ')));
        for (name, c) in [
            ("a", 'a'),
            ("zero", '0'),
            ("at", '@'),
            ("comma", ','),
            ("udieresis", 'ü'),
            ("Aring", 'Å'),
            ("germandbls", 'ß'),
            ("uni20AC", '€'),
            ("u1F600", '😀'),
            ("a.alt", 'a'),
        ] {
            assert_eq!(glyph(name), Some(c), "{name}");
        }
        for name in ["", ".notdef", "g12", "uniXYZW", "üü"] {
            assert_eq!(glyph(name), None, "{name}");
        }
    }
}
