#![allow(unsafe_code)] // DPAPI has no safe form in std.

use std::io;
use std::path::Path;
use std::ptr::{null, null_mut};

use windows_sys::Win32::Foundation::LocalFree;
use windows_sys::Win32::Security::Cryptography::{
    CRYPT_INTEGER_BLOB, CRYPTPROTECT_UI_FORBIDDEN, CryptProtectData, CryptUnprotectData,
};
use zeroize::{Zeroize, Zeroizing};

use crate::{Error, Result};

pub(super) const MARK: &str = "dpapi";

const EMPTY: CRYPT_INTEGER_BLOB = CRYPT_INTEGER_BLOB {
    cbData: 0,
    pbData: null_mut(),
};

pub(super) fn seal(_data: &Path, bound: &[u8], plain: &[u8]) -> Result<Vec<u8>> {
    let mut out = EMPTY;
    // SAFETY: the blobs point into slices that outlive the call, which only reads them; `out` is ours, and
    // what the call puts there is freed by `take`.
    let done = unsafe {
        CryptProtectData(
            &blob(plain),
            null(),
            &blob(bound),
            null(),
            null(),
            CRYPTPROTECT_UI_FORBIDDEN,
            &mut out,
        )
    };
    if done == 0 {
        let e = io::Error::last_os_error();
        return Err(Error::Key(format!(
            "Windows could not seal the secret: {e}"
        )));
    }
    Ok(take(out).to_vec())
}

pub(super) fn open(
    _data: &Path,
    bound: &[u8],
    sealed: &[u8],
) -> Result<Option<Zeroizing<Vec<u8>>>> {
    let mut out = EMPTY;
    // SAFETY: as in `seal`; no description is asked for, so there is none to free.
    let done = unsafe {
        CryptUnprotectData(
            &blob(sealed),
            null_mut(),
            &blob(bound),
            null(),
            null(),
            CRYPTPROTECT_UI_FORBIDDEN,
            &mut out,
        )
    };
    Ok((done != 0).then(|| take(out)))
}

fn blob(bytes: &[u8]) -> CRYPT_INTEGER_BLOB {
    CRYPT_INTEGER_BLOB {
        cbData: u32::try_from(bytes.len()).expect("a secret is at most some kilobytes"),
        pbData: bytes.as_ptr().cast_mut(),
    }
}

/// Copies what DPAPI wrote, overwrites it and frees it.
fn take(out: CRYPT_INTEGER_BLOB) -> Zeroizing<Vec<u8>> {
    if out.pbData.is_null() {
        return Zeroizing::default();
    }
    // SAFETY: a call that succeeded wrote `cbData` bytes there, made with LocalAlloc for us alone; nothing
    // uses them after this.
    unsafe {
        let bytes = std::slice::from_raw_parts_mut(out.pbData, out.cbData as usize);
        let copy = Zeroizing::new(bytes.to_vec());
        bytes.zeroize();
        LocalFree(out.pbData.cast());
        copy
    }
}
