//! The computer itself. Installers are for Windows; elsewhere there are no processes and no registry to
//! speak of, and the steps are only tested.

use std::ffi::OsStr;
use std::path::Path;
use std::time::{Duration, Instant};

use super::system::{Process, System, Value};
use crate::daemon::Daemon;
use crate::names::DAEMON;
use crate::{child, sys};

pub(crate) struct Real {
    daemon: Daemon,
    runtime: tokio::runtime::Runtime,
    started: Instant,
}

impl Real {
    pub(crate) fn new(data: &Path, programs: &Path) -> Self {
        Self {
            daemon: Daemon::new(data.to_owned(), programs.join(DAEMON)),
            runtime: tokio::runtime::Builder::new_current_thread()
                .enable_all()
                .build()
                .expect("a runtime of one thread"),
            started: Instant::now(),
        }
    }
}

impl System for Real {
    fn processes(&self) -> Vec<Process> {
        sys::processes()
    }

    fn end(&self, process: &Process) -> Result<(), String> {
        sys::end(process).map_err(|e| {
            let name = process.program.file_name().unwrap_or_default();
            format!("{} could not be ended: {e}", name.to_string_lossy())
        })
    }

    fn run(&self, program: &Path, args: &[&OsStr], limit: Duration) -> Result<String, String> {
        child::run(program, args, limit)
    }

    fn start(&self, program: &Path, args: &[&str]) -> Result<(), String> {
        sys::let_forward();
        // Not in the folder of the programs, which could then not be deleted.
        child::start(program, args, &std::env::temp_dir()).map_err(|e| e.to_string())
    }

    fn daemon(&self) -> Option<String> {
        self.runtime.block_on(self.daemon.version())
    }

    fn now(&self) -> Duration {
        self.started.elapsed()
    }

    fn pause(&self, time: Duration) {
        std::thread::sleep(time);
    }

    fn values(&self, key: &str) -> Result<Option<Vec<Value>>, String> {
        sys::registry::values(key)
    }

    fn set(&self, key: &str, value: &Value) -> Result<(), String> {
        sys::registry::set(key, value)
    }

    fn unset(&self, key: &str, name: &str) -> Result<(), String> {
        sys::registry::unset(key, name)
    }

    fn remove_key(&self, key: &str) -> Result<(), String> {
        sys::registry::remove_key(key)
    }

    fn environment_changed(&self) {
        sys::environment_changed();
    }
}
