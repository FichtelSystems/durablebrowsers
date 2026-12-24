//! What each system does in its own way. Both sides have the same functions.

use std::io::{PipeReader, PipeWriter};

#[cfg(unix)]
mod linux;
#[cfg(windows)]
mod windows;

#[cfg(unix)]
pub(crate) use linux::*;
#[cfg(windows)]
pub(crate) use windows::*;

/// A browser that was just started.
pub(crate) struct Started {
    pub(crate) child: Child,
    pub(crate) read: PipeReader,
    pub(crate) write: PipeWriter,
    pub(crate) said: PipeReader,
}
