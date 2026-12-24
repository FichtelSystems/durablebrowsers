//! Finds Chrome, starts it on a pipe, ends it with its cookies written, and repairs a start that fails.

mod args;
mod browser;
mod find;
pub mod folder;
mod launcher;
pub mod process;
mod said;
mod sys;

pub use browser::{Browser, Options, StartError};
pub use find::{Installed, find, newer};
pub use launcher::{Broken, Cause, Kind, Launcher, Started};

/// Ends every browser with this process, also when it is killed. Call it once, before the first start. On
/// Windows the whole process goes into a job object, so nothing it starts can outlive it; on Linux each
/// start asks for it by itself.
pub fn end_with_us() -> std::io::Result<()> {
    sys::end_with_us()
}
