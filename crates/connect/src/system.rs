//! What a setup needs from outside: the machine and the keys. Tests give fakes.

use std::fmt;
use std::io;
use std::time::Duration;

use futures::future::BoxFuture;
use tokio::io::{AsyncRead, AsyncWrite};

/// A program to run, with variables added to the ones this process has.
#[derive(Clone, Default)]
pub struct Cmd {
    pub program: String,
    pub args: Vec<String>,
    pub env: Vec<(String, String)>,
    pub dir: Option<String>,
    pub input: Vec<u8>,
}

/// Without the values of the variables and the input, which may be secrets.
impl fmt::Debug for Cmd {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        let names: Vec<_> = self.env.iter().map(|(name, _)| name).collect();
        f.debug_struct("Cmd")
            .field("program", &self.program)
            .field("args", &self.args)
            .field("env", &names)
            .finish_non_exhaustive()
    }
}

/// A program that runs and is spoken to. It ends when this is dropped.
pub struct Talk {
    pub input: Box<dyn AsyncWrite + Send + Unpin>,
    pub output: Box<dyn AsyncRead + Send + Unpin>,
    pub errors: Box<dyn AsyncRead + Send + Unpin>,
    pub program: Option<tokio::process::Child>,
}

/// Every outside effect of a setup. Paths are text, as the machine writes them.
pub trait System: Send + Sync {
    /// Whether this is Windows, which may have WSL distributions.
    fn windows(&self) -> bool;
    /// Runs a program to its end and gives what it printed. One that has not ended at the limit is ended.
    /// The error is in words, with the last line the program wrote to its error output.
    fn run(&self, cmd: Cmd, limit: Duration) -> BoxFuture<'_, Result<Vec<u8>, String>>;
    fn talk(&self, cmd: Cmd) -> Result<Talk, String>;
    fn read(&self, path: &str) -> io::Result<Vec<u8>>;
    /// Replaces a file in one step and makes its folder. A private one is for this user alone.
    fn write(&self, path: &str, data: &[u8], private: bool) -> io::Result<()>;
    /// Removes a file or an empty folder; one that is not there is fine.
    fn remove(&self, path: &str) -> io::Result<()>;
    fn exists(&self, path: &str) -> bool;
    /// A program on the PATH.
    fn find(&self, name: &str) -> Option<String>;
    /// A variable that is set and not empty.
    fn var(&self, name: &str) -> Option<String>;
    fn home(&self) -> String;
}

/// A key as a client sends it. Its text shows in no `Debug` output.
#[derive(Clone, PartialEq, Eq)]
pub struct Secret(String);

impl Secret {
    pub fn new(text: impl Into<String>) -> Secret {
        Secret(text.into())
    }

    /// The key itself: for the key file and for checking it, for nothing else.
    pub fn text(&self) -> &str {
        &self.0
    }

    /// The id in the key; none when this has not the form of a key.
    pub fn id(&self) -> Option<String> {
        let (id, secret) = self.0.strip_prefix("dbk_")?.split_once('_')?;
        let plain = |s: &str| !s.is_empty() && !s.contains(char::is_whitespace);
        (plain(id) && plain(secret)).then(|| format!("k_{id}"))
    }
}

impl fmt::Debug for Secret {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        f.write_str("Secret(***)")
    }
}

/// What the daemon says of a key.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum KeyState {
    Works,
    /// The daemon never had it, or lost it: a repair may make another one.
    Unknown,
    /// Somebody took it away, or its time is over: only a person's `connect` makes another one.
    Revoked,
}

/// The daemon's keys. Errors are in words.
pub trait Keys: Send + Sync {
    fn make<'a>(&'a self, name: &'a str) -> BoxFuture<'a, Result<Secret, String>>;
    /// `Err` when it cannot be known now; then nothing is changed.
    fn check<'a>(&'a self, key: &'a Secret) -> BoxFuture<'a, Result<KeyState, String>>;
    /// Revokes a key by its id. One that is gone or revoked already is fine.
    fn revoke<'a>(&'a self, id: &'a str) -> BoxFuture<'a, Result<(), String>>;
}
