//! The installer's steps on a played computer.

use std::collections::BTreeMap;

use super::Flags;
use super::fake::Fake;
use super::files::Journal;
use super::system::{System, Value};
use crate::names::{APP, DAEMON, OLD_LAUNCHER, RUN_KEY, UNINSTALLER};
use crate::updates::decide::Failed;

const SILENT: Flags = Flags {
    update: false,
    open: false,
    delete_data: false,
};

/// As 1.6.1 leaves a computer.
fn old_one() -> Fake {
    let fake = Fake::new();
    fake.write(DAEMON, "1.6.1");
    fake.write(OLD_LAUNCHER, "1.6.1");
    fake.write("durablebrowsers.old.exe", "1.6.0");
    let programs = fake.names.programs();
    let key = fake.names.uninstall_key();
    fake.put(&key, "DisplayVersion", "1.6.1");
    fake.put(&key, "UninstallString", "\"durablebrowsers.exe\" uninstall");
    let run = format!("\"{}\" tray", programs.join(OLD_LAUNCHER).display());
    fake.put(RUN_KEY, &fake.names.product, &run);
    let path = format!(r"C:\Go\bin;{}", programs.display());
    let path = Value::text("Path", Value::EXPANDED, &path);
    fake.set(&fake.names.environment_key(), &path).unwrap();
    let data = fake.names.data();
    std::fs::create_dir_all(&data).unwrap();
    std::fs::write(data.join("durablebrowsers.db"), "of 1.6.1").unwrap();
    fake
}

/// What the installer's script does between the two steps.
fn script(fake: &Fake, version: &str, how: &str) {
    fake.write(DAEMON, &format!("{version}{how}"));
    fake.write(APP, version);
    fake.write(UNINSTALLER, version);
    let key = fake.names.uninstall_key();
    fake.put(&key, "DisplayVersion", version);
    fake.put(&key, "UninstallString", "\"uninstall.exe\"");
    fake.put(&key, "MainBinaryName", APP);
    fake.put(&fake.names.product_key(), "", "the folder");
}

fn programs(fake: &Fake) -> BTreeMap<String, String> {
    fake.files(&fake.names.programs())
}

fn these(files: &[(&str, &str)]) -> BTreeMap<String, String> {
    let owned = |(name, text): &(&str, &str)| ((*name).to_owned(), (*text).to_owned());
    files.iter().map(owned).collect()
}

const NEW: [(&str, &str); 3] = [(DAEMON, "2.0.0"), (APP, "2.0.0"), (UNINSTALLER, "2.0.0")];

#[test]
fn a_first_installation_writes_its_entries_and_starts() {
    let fake = Fake::new();
    let flags = Flags {
        open: true,
        ..SILENT
    };
    fake.setup("2.0.0", flags).before().unwrap();
    script(&fake, "2.0.0", "");
    let said = fake.setup("2.0.0", flags).after().unwrap();
    assert_eq!(said, "durablebrowsers 2.0.0 is installed.");
    assert_eq!(programs(&fake), these(&NEW));
    let folder = fake.names.programs();
    let path = fake.value(&fake.names.environment_key(), "Path").unwrap();
    assert_eq!(path, folder.display().to_string());
    let run = fake.value(RUN_KEY, &fake.names.product).unwrap();
    assert_eq!(run, format!("\"{}\" --hidden", folder.join(APP).display()));
    let did = fake.did.borrow();
    assert_eq!(
        *did,
        [
            "durablebrowsers.exe start [2.0.0]",
            "start durablebrowsers-app.exe"
        ]
    );
}

#[test]
fn over_1_x_the_old_ends_properly_and_a_bridge_goes_on() {
    let fake = old_one();
    fake.daemon_runs("1.6.1");
    fake.runs(DAEMON, "tray");
    fake.runs(DAEMON, "window --with-tray");
    let bridge = fake.runs(DAEMON, "mcp");
    let elsewhere = fake.runs(DAEMON, "serve --data /somewhere/else");
    let stranger = {
        let mut running = fake.running.borrow_mut();
        let mut other = running[0].clone();
        other.pid = 42;
        other.program = "/other/durablebrowsers.exe".into();
        running.push(other);
        42
    };
    fake.setup("2.0.0", SILENT).before().unwrap();
    assert!(fake.names.data().join("updating").exists());
    assert_eq!(
        *fake.did.borrow(),
        [
            "end durablebrowsers.exe tray",
            "end durablebrowsers.exe window --with-tray",
            "durablebrowsers.exe stop [1.6.1]",
        ]
    );
    assert!(!fake.names.programs().join(DAEMON).exists());
    script(&fake, "2.0.0", "");
    let said = fake.setup("2.0.0", SILENT).after().unwrap();
    assert_eq!(said, "durablebrowsers 2.0.0 is installed instead of 1.6.1.");
    for pid in [bridge, elsewhere, stranger] {
        assert!(fake.is_running(pid), "{pid}");
    }
    assert_eq!(programs(&fake), these(&NEW));
    let data = fake.files(&fake.names.data());
    let want = these(&[("durablebrowsers.db", "of 1.6.1"), ("browsers.db", "2.0.0")]);
    assert_eq!(data, want);
    // PATH held the folder already.
    let path = fake.value(&fake.names.environment_key(), "Path").unwrap();
    assert_eq!(path.matches("Programs").count(), 1);
    let run = fake.value(RUN_KEY, &fake.names.product).unwrap();
    assert!(run.ends_with("--hidden"), "{run}");
    assert_eq!(
        fake.did.borrow().last().unwrap(),
        "start durablebrowsers-app.exe --hidden"
    );
}

#[test]
fn a_daemon_that_does_not_answer_gives_way_to_the_old_one() {
    let fake = old_one();
    let before = programs(&fake);
    let registry = fake.registry.borrow().clone();
    fake.daemon_runs("1.6.1");
    fake.runs(DAEMON, "tray");
    fake.setup("2.0.0", SILENT).before().unwrap();
    script(&fake, "2.0.0", " silent");
    fake.did.borrow_mut().clear();
    let why = fake.setup("2.0.0", SILENT).after().unwrap_err();
    assert!(
        why.starts_with("durablebrowsers 2.0.0 was not installed: "),
        "{why}"
    );
    assert!(why.contains("1.6.1 is back."), "{why}");
    let mut now = programs(&fake);
    assert_eq!(
        now.remove("durablebrowsers.old.exe"),
        None,
        "a leftover stays"
    );
    let mut before = before;
    before.remove("durablebrowsers.old.exe");
    assert_eq!(now, before);
    assert_eq!(*fake.registry.borrow(), registry);
    assert_eq!(
        *fake.did.borrow(),
        [
            "durablebrowsers.exe start [2.0.0]",
            "end durablebrowsers.exe serve",
            "durablebrowsers.exe start [1.6.1]",
            "start durablebrowsersw.exe tray",
        ]
    );
    assert_eq!(fake.daemon().unwrap(), "1.6.1");
    let data = fake.files(&fake.names.data());
    assert_eq!(data["durablebrowsers.db"], "of 1.6.1");
    assert!(
        !data.contains_key("updating") && !data.contains_key("durablebrowsers.db.before-update")
    );
    // It is not tried again by itself.
    let failed = Failed::read(&fake.names.data()).unwrap();
    assert_eq!(failed.version, "2.0.0");
    assert!(failed.why.contains("60 s"), "{}", failed.why);
}

#[test]
fn a_database_that_the_new_daemon_changed_is_put_back() {
    let fake = Fake::new();
    fake.write(DAEMON, "2.0.0");
    fake.write(APP, "2.0.0");
    let data = fake.names.data();
    std::fs::create_dir_all(&data).unwrap();
    std::fs::write(data.join("browsers.db"), "with history").unwrap();
    std::fs::write(data.join("browsers.db-wal"), "last steps").unwrap();
    let update = Flags {
        update: true,
        open: true,
        ..SILENT
    };
    fake.runs(APP, "--hidden");
    fake.setup("2.0.1", update).before().unwrap();
    script(&fake, "2.0.1", " silent");
    fake.setup("2.0.1", update).after().unwrap_err();
    let files = fake.files(&data);
    // The old daemon has opened it since: the played one writes its version.
    assert_eq!(files["browsers.db"], "2.0.0");
    assert_eq!(files["browsers.db-wal"], "last steps");
    assert_eq!(
        fake.did.borrow().last().unwrap(),
        "start durablebrowsers-app.exe"
    );
}

#[test]
fn an_update_leaves_the_entries_as_the_person_wants_them() {
    let fake = Fake::new();
    fake.write(DAEMON, "2.0.0");
    fake.write(APP, "2.0.0");
    let update = Flags {
        update: true,
        ..SILENT
    };
    fake.setup("2.0.1", update).before().unwrap();
    script(&fake, "2.0.1", "");
    fake.setup("2.0.1", update).after().unwrap();
    assert_eq!(fake.value(RUN_KEY, &fake.names.product), None);
    assert_eq!(fake.value(&fake.names.environment_key(), "Path"), None);
}

#[test]
fn a_daemon_that_a_bridge_started_again_is_stopped_too() {
    let fake = old_one();
    fake.daemon_runs("1.6.1");
    fake.bridge_restarts.set(true);
    fake.setup("2.0.0", SILENT).before().unwrap();
    assert!(!fake.is_running(77));
    // Asked each time, never just ended.
    let stop = "durablebrowsers.exe stop [1.6.1]";
    assert_eq!(*fake.did.borrow(), [stop, stop]);
}

#[test]
fn a_daemon_that_hangs_is_ended() {
    let fake = old_one();
    let daemon = fake.daemon_runs("1.6.1");
    fake.hangs.set(true);
    fake.setup("2.0.0", SILENT).before().unwrap();
    assert!(!fake.is_running(daemon));
}

#[test]
fn an_installer_that_stops_half_way_changes_nothing() {
    let fake = old_one();
    fake.daemon_runs("1.6.1");
    fake.setup("2.0.0", SILENT).before().unwrap();
    // Some of the files are written, then the disk is full.
    fake.write(APP, "2.0.0");
    let why = fake
        .setup("2.0.0", SILENT)
        .undo("the disk is full")
        .unwrap_err();
    assert!(why.contains("the disk is full. 1.6.1 is back."), "{why}");
    let old = these(&[(DAEMON, "1.6.1"), (OLD_LAUNCHER, "1.6.1")]);
    assert_eq!(programs(&fake), old);
    assert_eq!(fake.daemon().unwrap(), "1.6.1");
    // Asked again, there is nothing to take back.
    assert_eq!(fake.setup("2.0.0", SILENT).undo("").unwrap(), "");
}

#[test]
fn an_installation_that_was_cut_off_is_ended_by_the_next() {
    let fake = old_one();
    fake.setup("2.0.0", SILENT).before().unwrap();
    fake.write(APP, "2.0.0");
    fake.setup("2.0.0", SILENT).before().unwrap();
    script(&fake, "2.0.0", "");
    let said = fake.setup("2.0.0", SILENT).after().unwrap();
    assert!(said.ends_with("instead of 1.6.1."), "{said}");
    assert_eq!(programs(&fake), these(&NEW));
}

#[test]
fn a_first_installation_that_fails_leaves_nothing() {
    let fake = Fake::new();
    fake.setup("2.0.0", SILENT).before().unwrap();
    script(&fake, "2.0.0", " silent");
    fake.setup("2.0.0", SILENT).after().unwrap_err();
    assert_eq!(programs(&fake), these(&[]));
    assert!(fake.registry.borrow().is_empty());
}

#[test]
fn an_older_version_is_refused_before_anything_changes() {
    let fake = Fake::new();
    script(&fake, "2.1.0", "");
    let daemon = fake.daemon_runs("2.1.0");
    let why = fake.setup("2.0.9", SILENT).before().unwrap_err();
    assert!(why.contains("newer than 2.0.9"), "{why}");
    assert!(fake.is_running(daemon) && Journal::read(&fake.names.programs()).is_none());
    // The same one again is a repair.
    fake.setup("2.1.0", SILENT).before().unwrap();
}

#[test]
fn uninstalling_ends_everything_and_keeps_the_logins() {
    let fake = old_one();
    fake.setup("2.0.0", SILENT).before().unwrap();
    script(&fake, "2.0.0", "");
    fake.setup("2.0.0", SILENT).after().unwrap();
    fake.runs(APP, "--hidden");
    let bridge = fake.runs(DAEMON, "mcp");
    fake.did.borrow_mut().clear();
    let said = fake.setup("2.0.0", SILENT).remove().unwrap();
    let data = fake.names.data();
    assert!(
        said.ends_with(r"stay in %USERPROFILE%\.durablebrowsers-test."),
        "{said}"
    );
    assert_eq!(
        *fake.did.borrow(),
        [
            "durablebrowsers.exe connect [2.0.0]",
            "end durablebrowsers-app.exe --hidden",
            "durablebrowsers.exe stop [2.0.0]",
        ]
    );
    assert!(fake.is_running(bridge));
    // The script deletes these two itself.
    let left = these(&[(APP, "2.0.0"), (UNINSTALLER, "2.0.0")]);
    assert_eq!(programs(&fake), left);
    assert_eq!(fake.value(RUN_KEY, &fake.names.product), None);
    let path = fake.value(&fake.names.environment_key(), "Path").unwrap();
    assert_eq!(path, r"C:\Go\bin");
    assert!(data.join("durablebrowsers.db").exists());

    let flags = Flags {
        delete_data: true,
        ..SILENT
    };
    fake.setup("2.0.0", flags).remove().unwrap();
    assert!(!data.exists());
}
