//! A computer that is played: real files in a temporary folder, and programs that are what their file says
//! (`1.6.1`, `2.0.0`, `2.0.0 silent`).

use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;
use std::ffi::OsStr;
use std::path::{Path, PathBuf};
use std::time::Duration;

use super::system::{Process, System, Value};
use super::{Flags, Setup};
use crate::names::{DAEMON, Names};

pub(crate) struct Fake {
    pub(crate) names: Names,
    _folder: tempfile::TempDir,
    pub(crate) running: RefCell<Vec<Process>>,
    /// What the running daemon answers as its version.
    answers: RefCell<Option<String>>,
    pub(crate) registry: RefCell<BTreeMap<String, Vec<Value>>>,
    /// What was done, in order.
    pub(crate) did: RefCell<Vec<String>>,
    clock: Cell<Duration>,
    next: Cell<u32>,
    /// A bridge starts the old daemon again once it was stopped.
    pub(crate) bridge_restarts: Cell<bool>,
    /// The daemon answers nothing any more and does not end when asked.
    pub(crate) hangs: Cell<bool>,
}

impl Fake {
    pub(crate) fn new() -> Self {
        let folder = tempfile::tempdir().unwrap();
        let root = folder.path();
        let names = Names {
            product: "durablebrowsers-test".into(),
            local: root.join("local"),
            roaming: root.join("roaming"),
            home: root.join("home"),
        };
        std::fs::create_dir_all(names.programs()).unwrap();
        Self {
            names,
            _folder: folder,
            running: RefCell::default(),
            answers: RefCell::default(),
            registry: RefCell::default(),
            did: RefCell::default(),
            clock: Cell::default(),
            next: Cell::new(1_000_000),
            bridge_restarts: Cell::default(),
            hangs: Cell::default(),
        }
    }

    pub(crate) fn setup(&self, version: &str, flags: Flags) -> Setup<'_> {
        Setup {
            names: self.names.clone(),
            programs: self.names.programs(),
            data: self.names.data(),
            version: version.into(),
            flags,
            system: self,
        }
    }

    pub(crate) fn write(&self, name: &str, text: &str) {
        std::fs::write(self.names.programs().join(name), text).unwrap();
    }

    /// Runs a program of the folder, or a bridge among them.
    pub(crate) fn runs(&self, name: &str, args: &str) -> u32 {
        let pid = self.next.get();
        self.next.set(pid + 1);
        self.running.borrow_mut().push(Process {
            pid,
            program: self.names.programs().join(name),
            args: args.split_whitespace().map(str::to_owned).collect(),
        });
        pid
    }

    pub(crate) fn is_running(&self, pid: u32) -> bool {
        self.running.borrow().iter().any(|p| p.pid == pid)
    }

    pub(crate) fn daemon_runs(&self, version: &str) -> u32 {
        *self.answers.borrow_mut() = Some(version.to_owned());
        self.runs(DAEMON, "serve")
    }

    pub(crate) fn files(&self, folder: &Path) -> BTreeMap<String, String> {
        let files = std::fs::read_dir(folder).into_iter().flatten().flatten();
        files
            .map(|file| {
                let text = std::fs::read_to_string(file.path()).unwrap_or_default();
                (file.file_name().to_string_lossy().into_owned(), text)
            })
            .collect()
    }

    pub(crate) fn value(&self, key: &str, name: &str) -> Option<String> {
        let registry = self.registry.borrow();
        let value = registry.get(key)?.iter().find(|value| value.name == name)?;
        value.as_text()
    }

    pub(crate) fn put(&self, key: &str, name: &str, text: &str) {
        self.set(key, &Value::text(name, Value::TEXT, text))
            .unwrap();
    }

    fn note(&self, what: String) {
        self.did.borrow_mut().push(what);
    }

    fn data_exists(&self) -> PathBuf {
        let data = self.names.data();
        std::fs::create_dir_all(&data).unwrap();
        data
    }
}

impl System for Fake {
    /// A program that was renamed runs under its new name, as Windows tells it.
    fn processes(&self) -> Vec<Process> {
        self.running.borrow().clone()
    }

    fn end(&self, process: &Process) -> Result<(), String> {
        let name = process.program.file_name().unwrap().to_string_lossy();
        self.note(
            format!("end {name} {}", process.args.join(" "))
                .trim_end()
                .into(),
        );
        self.running.borrow_mut().retain(|p| p.pid != process.pid);
        if process.args.first().is_some_and(|arg| arg == "serve") {
            *self.answers.borrow_mut() = None;
        }
        Ok(())
    }

    fn run(&self, program: &Path, args: &[&OsStr], _limit: Duration) -> Result<String, String> {
        let text = std::fs::read_to_string(program).map_err(|e| e.to_string())?;
        let name = program.file_name().unwrap().to_string_lossy();
        let (version, silent) = match text.split_once(' ') {
            Some((version, _)) => (version.to_owned(), true),
            None => (text, false),
        };
        let command = args[0].to_string_lossy();
        if command != "version" {
            self.note(format!("{name} {command} [{version}]"));
        }
        let data = self.data_exists();
        match &*command {
            "version" if version.starts_with('1') => Ok(version),
            "version" => Ok(format!("durablebrowsers {version}")),
            "start" => {
                self.running.borrow_mut().push(Process {
                    pid: self.next.replace(self.next.get() + 1),
                    program: program.to_owned(),
                    args: vec!["serve".into()],
                });
                std::fs::write(data.join("browsers.db"), &version).unwrap();
                if silent {
                    self.clock.set(self.clock.get() + Duration::from_secs(60));
                    return Err("durablebrowsers.exe was not done after 60 s".into());
                }
                *self.answers.borrow_mut() = Some(version);
                Ok(String::new())
            }
            "stop" if self.hangs.get() => Err("the daemon does not end".into()),
            "stop" => {
                let programs = self.names.programs();
                let serves = |p: &Process| p.program.starts_with(&programs) && p.args == ["serve"];
                self.running.borrow_mut().retain(|p| !serves(p));
                *self.answers.borrow_mut() = None;
                if self.bridge_restarts.replace(false) {
                    let moved = crate::names::aside(DAEMON, 1);
                    let program = self.names.programs().join(moved);
                    self.running.borrow_mut().push(Process {
                        pid: 77,
                        program,
                        args: vec!["serve".into()],
                    });
                }
                Ok(String::new())
            }
            _ => Ok(String::new()),
        }
    }

    fn start(&self, program: &Path, args: &[&str]) -> Result<(), String> {
        let name = program.file_name().unwrap().to_string_lossy();
        self.note(format!("start {name} {}", args.join(" ")).trim_end().into());
        Ok(())
    }

    fn daemon(&self) -> Option<String> {
        self.answers.borrow().clone().filter(|_| !self.hangs.get())
    }

    fn now(&self) -> Duration {
        self.clock.get()
    }

    fn pause(&self, time: Duration) {
        self.clock.set(self.clock.get() + time);
    }

    fn values(&self, key: &str) -> Result<Option<Vec<Value>>, String> {
        Ok(self.registry.borrow().get(key).cloned())
    }

    fn set(&self, key: &str, value: &Value) -> Result<(), String> {
        let mut registry = self.registry.borrow_mut();
        let values = registry.entry(key.to_owned()).or_default();
        values.retain(|old| old.name != value.name);
        values.push(value.clone());
        Ok(())
    }

    fn unset(&self, key: &str, name: &str) -> Result<(), String> {
        if let Some(values) = self.registry.borrow_mut().get_mut(key) {
            values.retain(|value| value.name != name);
        }
        Ok(())
    }

    fn remove_key(&self, key: &str) -> Result<(), String> {
        self.registry.borrow_mut().remove(key);
        Ok(())
    }

    fn environment_changed(&self) {}
}
