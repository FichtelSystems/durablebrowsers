//! Sealed so that only this user on this computer opens it, as the part of the secret that it is.

use std::path::Path;

use zeroize::Zeroizing;

use crate::Result;

#[cfg(windows)]
#[path = "seal/dpapi.rs"]
mod system;
#[cfg(unix)]
#[path = "seal/file.rs"]
mod system;

/// What the store keeps of how a secret was sealed.
pub(crate) const MARK: &str = system::MARK;

#[derive(Clone, Copy, Debug)]
pub(crate) enum Part {
    Value,
    Code,
}

/// Sealed bytes open only with the same: neither another secret's nor the other part's do. A name holds no
/// NUL, so no two are alike.
fn bound(name: &str, part: Part) -> Vec<u8> {
    let part = match part {
        Part::Value => "value",
        Part::Code => "code",
    };
    format!("durablebrowsers secret\0{part}\0{name}").into_bytes()
}

pub(crate) fn seal(data: &Path, name: &str, part: Part, plain: &[u8]) -> Result<Vec<u8>> {
    system::seal(data, &bound(name, part), plain)
}

/// `None` when it cannot be opened here.
pub(crate) fn open(
    data: &Path,
    name: &str,
    part: Part,
    sealed: &[u8],
) -> Result<Option<Zeroizing<Vec<u8>>>> {
    system::open(data, &bound(name, part), sealed)
}
