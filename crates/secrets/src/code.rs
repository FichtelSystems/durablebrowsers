//! One-time codes of RFC 6238. No reason a seed is refused repeats it.

use std::time::Duration;

use hmac::{Hmac, KeyInit, Mac};
use sha1::Sha1;
use sha2::{Sha256, Sha512};
use url::Url;
use zeroize::Zeroizing;

use crate::Text;

/// 16 characters of base32.
const SHORTEST: usize = 10;
const LONGEST: usize = 4096;
const NOT_A_SEED: &str = "it is base32 (the letters A to Z and the digits 2 to 7, as the site shows it for typing), \
     or an otpauth://totp/ address";

type Read<T> = std::result::Result<T, &'static str>;

#[derive(Clone, Copy, PartialEq, Eq)]
enum Hash {
    Sha1 = 1,
    Sha256 = 2,
    Sha512 = 3,
}

/// What the codes are made of.
pub(crate) struct Code {
    hash: Hash,
    digits: u8,
    /// Seconds a code is good for.
    period: u16,
    seed: Zeroizing<Vec<u8>>,
}

impl Code {
    /// Reads a seed in base32 or an `otpauth://totp/` address.
    pub(crate) fn read(text: &str) -> Read<Code> {
        let text = text.trim();
        if text.len() > LONGEST {
            return Err("it is longer than 4096 characters");
        }
        let is_address = text
            .get(..10)
            .is_some_and(|start| start.eq_ignore_ascii_case("otpauth://"));
        let code = if is_address {
            let url = Url::parse(text).map_err(|_| "the otpauth address cannot be read")?;
            let code = read_address(&url);
            drop(Zeroizing::new(String::from(url)));
            code?
        } else {
            Code {
                hash: Hash::Sha1,
                digits: 6,
                period: 30,
                seed: base32(text).ok_or(NOT_A_SEED)?,
            }
        };
        if code.seed.len() < SHORTEST {
            return Err("a seed has at least 16 characters of base32");
        }
        Ok(code)
    }

    pub(crate) fn to_bytes(&self) -> Zeroizing<Vec<u8>> {
        let [high, low] = self.period.to_be_bytes();
        let mut bytes = Zeroizing::new(Vec::with_capacity(4 + self.seed.len()));
        bytes.extend([self.hash as u8, self.digits, high, low]);
        bytes.extend_from_slice(&self.seed);
        bytes
    }

    pub(crate) fn from_bytes(bytes: &[u8]) -> Option<Code> {
        let (&[hash, digits, high, low], seed) = bytes.split_first_chunk()?;
        let hash = [Hash::Sha1, Hash::Sha256, Hash::Sha512]
            .into_iter()
            .find(|h| *h as u8 == hash)?;
        Some(Code {
            hash,
            digits: Some(digits).filter(|d| (6..=8).contains(d))?,
            period: Some(u16::from_be_bytes([high, low])).filter(|p| (10..=300).contains(p))?,
            seed: Zeroizing::new(seed.to_vec()),
        })
    }

    /// The code of a moment, in time since 1970.
    pub(crate) fn at(&self, now: Duration) -> Text {
        let count = (now.as_secs() / u64::from(self.period)).to_be_bytes();
        let sum = match self.hash {
            Hash::Sha1 => mac::<Hmac<Sha1>>(&self.seed, &count),
            Hash::Sha256 => mac::<Hmac<Sha256>>(&self.seed, &count),
            Hash::Sha512 => mac::<Hmac<Sha512>>(&self.seed, &count),
        };
        let at = usize::from(sum[sum.len() - 1] & 0x0f);
        let number = u32::from_be_bytes([sum[at] & 0x7f, sum[at + 1], sum[at + 2], sum[at + 3]]);
        let width = usize::from(self.digits);
        format!("{:0width$}", number % 10_u32.pow(self.digits.into())).into()
    }

    /// How long the code of a moment is still good.
    pub(crate) fn left(&self, now: Duration) -> Duration {
        let period = u64::from(self.period);
        Duration::from_secs((now.as_secs() / period + 1) * period) - now
    }
}

fn mac<M: Mac + KeyInit>(seed: &[u8], count: &[u8]) -> Zeroizing<Vec<u8>> {
    let mut mac = <M as KeyInit>::new_from_slice(seed).expect("HMAC takes a key of any length");
    mac.update(count);
    Zeroizing::new(mac.finalize().into_bytes().to_vec())
}

fn read_address(url: &Url) -> Read<Code> {
    if !url
        .host_str()
        .is_some_and(|h| h.eq_ignore_ascii_case("totp"))
    {
        return Err("only the address of codes by time is taken, otpauth://totp/");
    }
    let (mut secret, mut algorithm, mut digits, mut period) = (None, None, None, None);
    for (name, value) in url.query_pairs() {
        let value = Zeroizing::new(value.into_owned());
        let place = match &*name {
            "secret" => &mut secret,
            "algorithm" => &mut algorithm,
            "digits" => &mut digits,
            "period" => &mut period,
            _ => continue,
        };
        if place.replace(value).is_some() {
            return Err("the otpauth address names a part twice");
        }
    }
    let hash = match algorithm.map(|a| Zeroizing::new(a.to_ascii_uppercase())) {
        None => Hash::Sha1,
        Some(name) => match name.as_str() {
            "SHA1" => Hash::Sha1,
            "SHA256" => Hash::Sha256,
            "SHA512" => Hash::Sha512,
            _ => return Err("the algorithm of the codes is SHA1, SHA256 or SHA512"),
        },
    };
    let number = |text: Option<Zeroizing<String>>, usual: u16| match text {
        None => Some(usual),
        Some(text) => text.parse::<u16>().ok(),
    };
    Ok(Code {
        hash,
        digits: number(digits, 6)
            .and_then(|n| u8::try_from(n).ok())
            .filter(|n| (6..=8).contains(n))
            .ok_or("a code has 6 to 8 digits")?,
        period: number(period, 30)
            .filter(|n| (10..=300).contains(n))
            .ok_or("the period of a code is 10 to 300 seconds")?,
        seed: secret.and_then(|s| base32(&s)).ok_or(NOT_A_SEED)?,
    })
}

/// Spaces and dashes, as sites show a seed in groups, are passed over.
fn base32(text: &str) -> Option<Zeroizing<Vec<u8>>> {
    // Of its full size from the start: one that grows leaves copies behind.
    let mut bytes = Zeroizing::new(Vec::with_capacity(text.len()));
    let (mut held, mut bits, mut count) = (0_u32, 0, 0);
    let digits = text.trim().trim_end_matches('=').bytes();
    for b in digits.filter(|b| !matches!(b, b' ' | b'\t' | b'-')) {
        let digit = match b.to_ascii_uppercase() {
            b @ b'A'..=b'Z' => b - b'A',
            b @ b'2'..=b'7' => b - b'2' + 26,
            _ => return None,
        };
        held = held << 5 | u32::from(digit);
        (bits, count) = (bits + 5, count + 1);
        if bits >= 8 {
            bits -= 8;
            bytes.push((held >> bits) as u8);
            held &= (1 << bits) - 1;
        }
    }
    // These lengths no whole number of bytes has.
    (!matches!(count % 8, 1 | 3 | 6)).then_some(bytes)
}

#[cfg(test)]
mod tests {
    use super::*;

    const SEED: &str = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ";
    const PLAIN: &[u8] = b"12345678901234567890";

    fn code(hash: Hash, digits: u8, seed: &[u8]) -> Code {
        Code {
            hash,
            digits,
            period: 30,
            seed: Zeroizing::new(seed.to_vec()),
        }
    }

    #[test]
    fn the_vectors_of_rfc_6238() {
        let long: Vec<u8> = PLAIN.iter().copied().cycle().take(64).collect();
        let all = [
            code(Hash::Sha1, 8, PLAIN),
            code(Hash::Sha256, 8, &long[..32]),
            code(Hash::Sha512, 8, &long),
        ];
        for (at, wanted) in [
            (59, ["94287082", "46119246", "90693936"]),
            (1_111_111_109, ["07081804", "68084774", "25091201"]),
            (1_111_111_111, ["14050471", "67062674", "99943326"]),
            (1_234_567_890, ["89005924", "91819424", "93441116"]),
            (2_000_000_000, ["69279037", "90698825", "38618901"]),
            (20_000_000_000, ["65353130", "77737706", "47863826"]),
        ] {
            let at = Duration::from_secs(at);
            let made = all.each_ref().map(|code| code.at(at));
            assert_eq!(made.each_ref().map(Text::expose), wanted);
            let short = code(Hash::Sha1, 6, PLAIN).at(at);
            assert_eq!(short.expose(), &wanted[0][2..]);
        }
    }

    #[test]
    fn a_code_ends_with_its_period() {
        let code = code(Hash::Sha1, 6, PLAIN);
        assert_eq!(code.left(Duration::from_secs(59)), Duration::from_secs(1));
        assert_eq!(code.left(Duration::from_secs(60)), Duration::from_secs(30));
        assert_eq!(
            code.left(Duration::from_millis(1_500)),
            Duration::from_millis(28_500)
        );
    }

    #[test]
    fn a_seed_is_read_as_sites_show_it() {
        for text in [
            SEED.to_owned(),
            SEED.to_lowercase(),
            format!(" {SEED}==== "),
            "gezd gnbv gy3t qojq gezd gnbv gy3t qojq".into(),
            "GEZD-GNBV-GY3T-QOJQ-GEZD-GNBV-GY3T-QOJQ".into(),
            format!("otpauth://totp/Shop:me?secret={SEED}&issuer=Shop"),
            format!("OTPAUTH://TOTP/x?secret={SEED}&algorithm=sha1&digits=6&period=30"),
        ] {
            let read = Code::read(&text).unwrap_or_else(|why| panic!("{text}: {why}"));
            assert_eq!(*read.seed, PLAIN, "{text}");
            assert!(read.hash == Hash::Sha1 && (read.digits, read.period) == (6, 30));
        }
        let address = format!("otpauth://totp/x?secret={SEED}&algorithm=SHA512&digits=8&period=60");
        let kept = Code::from_bytes(&Code::read(&address).unwrap().to_bytes()).unwrap();
        assert!(kept.hash == Hash::Sha512 && (kept.digits, kept.period) == (8, 60));
        assert_eq!(*kept.seed, PLAIN);
        for wrong in [
            &[][..],
            &[1, 6, 0],
            &[9, 6, 0, 30, 1],
            &[1, 6, 0, 0, 1],
            &[1, 99, 0, 30],
        ] {
            assert!(Code::from_bytes(wrong).is_none(), "{wrong:?}");
        }
    }

    #[test]
    fn a_wrong_seed_is_refused_and_not_repeated() {
        let address = |rest: &str| format!("otpauth://totp/x?secret={SEED}{rest}");
        for text in [
            String::new(),
            "not base32!".into(),
            "GEZDGNBV".into(),
            SEED[..17].into(),
            format!("{SEED}1"),
            format!("{SEED}Ä"),
            "A".repeat(4097),
            format!("otpauth://hotp/x?secret={SEED}"),
            format!("https://totp/x?secret={SEED}"),
            "otpauth://totp/x".into(),
            "otpauth://totp/x?secret=GEZDGNBV".into(),
            address("&secret=GEZDGNBVGY3TQOJQ"),
            address("&algorithm=MD5"),
            address("&digits=5"),
            address("&digits=9"),
            address("&digits=x"),
            address("&digits=262"),
            address("&period=0"),
            address("&period=301"),
            address("&period="),
        ] {
            let why = Code::read(&text)
                .err()
                .unwrap_or_else(|| panic!("{text} was taken"));
            assert!(text.is_empty() || !why.contains(&text));
            assert!(!why.contains("GEZD"), "{why}");
        }
    }
}
