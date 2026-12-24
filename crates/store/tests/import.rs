use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

use rusqlite::{Connection, params};
use sha2::{Digest, Sha256};
use store::{Error, Imported, Look, State, Store};

const VERSION_20: &str = include_str!("old/version-20.sql");
const VERSION_30: &str = include_str!("old/version-30.sql");

const WORK: &str = r#"
INSERT INTO workspaces (id, name, created_at, deleted_at) VALUES ('ws_a', 'default', 1, 0), ('ws_b', 'side', 2, 0), ('ws_c', 'gone', 3, 9);
INSERT INTO projects (id, workspace_id, path, name, remote, created_at) VALUES
    ('pj_a', 'ws_a', '/code/shop', 'shop', '', 1),
    ('pj_b', 'ws_b', '/code/shop', 'webshop', 'https://me:pw@git.example/webshop.git', 2),
    ('pj_c', 'ws_c', '/code/gone', 'gone', '', 3);
INSERT INTO profiles (id, workspace_id, name, mode, created_at, last_used_at, trashed_at) VALUES
    ('p_a', 'ws_a', 'mail', 'full', 1, 50, 0), ('p_b', 'ws_b', 'mail', 'full', 2, 60, 0),
    ('p_t', 'ws_a', 'old', 'full', 2, 0, 9), ('p_l', 'ws_a', 'light', 'light', 2, 0, 0);
INSERT INTO sessions (id, workspace_id, profile_id, name, key_id, client, project_id, agent, kind, state, reason, url, title, created_at, last_used_at, closed_at, viewport, motion, keep) VALUES
    ('s_live', 'ws_a', 'p_a', 'buy', 'k_a', 'main', 'pj_a', 'claude-code', 'browser', 'live', '', 'https://shop.example/', 'Shop', 100, 900, 0, '{"width":800}', 'reduced', 0),
    ('s_slept', 'ws_b', 'p_b', 'buy', 'k_a', '', 'pj_b', '', 'browser', 'hibernated', 'idle', 'https://mail.example/b', 'B', 101, 800, 0, '', '', 1),
    ('s_shut', 'ws_a', 'p_t', 'buy', 'k_a', '', '', '', 'tab', 'closed', 'done', 'about:blank', '', 102, 700, 750, '', '', 0),
    ('s_gone', 'ws_c', '', '', '', '', '', '', 'tab', 'closed', '', '', '', 1, 1, 1, '', '', 0);
INSERT INTO saved_tabs (session_id, tab, saved_at) VALUES ('s_slept', '{"url":"https://mail.example/b","title":"B","scrollY":40.5,"origin":"https://mail.example","storage":[["k","v"]],"others":[{"url":"https://a.example/","title":"A","id":"t1"},{"url":"https://c.example/","title":"C"}],"id":"t2","position":1}', 790);
INSERT INTO clients (workspace_id, key_id, label, project_id, agent, session_id, last_call_at) VALUES
    ('ws_a', 'k_a', 'main', 'pj_a', 'claude-code', 's_live', 900),
    ('ws_a', 'k_out', '', '', '', '', 1);
"#;

/// What version 20 had no place for: a client in a second project, and steps.
const STEPS: &str = r#"
INSERT INTO clients (workspace_id, key_id, label, project_id, agent, session_id, last_call_at) VALUES ('ws_a', 'k_a', 'main', '', 'claude-code', 's_shut', 700);
INSERT INTO replays (session_id, workspace_id, started_at, last_at, steps) VALUES ('s_live', 'ws_a', 100, 300, 3), ('s_lost', 'ws_a', 1, 1, 1);
INSERT INTO replay_steps (session_id, n, tool, args, elements, url_before, url_after, at, millis, failed, width, height, before, after) VALUES
    ('s_live', 1, 'browser_navigate', 'url=https://shop.example', '', '', 'https://shop.example/', 100, 20, 0, 1280, 720, '0001-b.jpg', '0001-a.jpg'),
    ('s_live', 2, 'browser_click', 'ref=e5', '[{"ref":"e5","locator":{"v":1,"role":"button","name":"Sign in","nth":1,"of":1},"box":{"x":1,"y":2,"width":3,"height":4}}]', 'https://shop.example/', 'https://login.example/', 200, 30, 0, 1280, 720, '0001-a.jpg', '0002-a.jpg'),
    ('s_live', 3, 'browser_click', 'ref=e9', '', 'https://login.example/', '', 300, 30, 1, 1280, 720, '0002-a.jpg', '../../owner.token'),
    ('s_lost', 1, 'browser_click', '', '', '', '', 1, 1, 0, 0, 0, '', '');
"#;

fn add_keys(db: &Connection) {
    let hash = Sha256::digest("5ec2e7").to_vec();
    for (id, kind, workspace, role, expires, revoked) in [
        ("k_a", "workspace", Some("ws_a"), "control", 0i64, 0),
        ("k_later", "workspace", Some("ws_b"), "control", i64::MAX, 0),
        ("k_past", "workspace", Some("ws_a"), "control", 5, 0),
        ("k_out", "workspace", Some("ws_a"), "control", 0, 5),
        ("k_view", "workspace", Some("ws_a"), "view", 0, 0),
        ("k_app", "app", None, "control", 0, 0),
    ] {
        db.execute(
            "INSERT INTO keys (id, kind, workspace_id, name, hash, created_at, role, expires_at, revoked_at)
             VALUES (?1, ?2, ?3, ?1, ?4, 1, ?5, ?6, ?7)",
            params![id, kind, workspace, hash, role, expires, revoked],
        )
        .unwrap();
    }
}

/// The folder as a daemon that was killed leaves it: everything still in the log, and no `-shm`.
fn old_folder(schema: &str, rows: &[&str]) -> tempfile::TempDir {
    let made = tempfile::tempdir().unwrap();
    let dir = tempfile::tempdir().unwrap();
    let db = Connection::open(made.path().join("durablebrowsers.db")).unwrap();
    db.execute_batch("PRAGMA journal_mode = WAL; PRAGMA wal_autocheckpoint = 0;")
        .unwrap();
    db.execute_batch(schema).unwrap();
    for rows in rows {
        db.execute_batch(rows).unwrap();
    }
    add_keys(&db);
    for file in ["durablebrowsers.db", "durablebrowsers.db-wal"] {
        fs::copy(made.path().join(file), dir.path().join(file)).unwrap();
    }
    dir
}

fn files(dir: &Path) -> BTreeMap<String, Vec<u8>> {
    fs::read_dir(dir)
        .unwrap()
        .map(|f| f.unwrap())
        .map(|f| (f.file_name().into_string().unwrap(), f.path()))
        .filter(|(name, _)| !name.starts_with("browsers.db"))
        .map(|(name, path)| (name, fs::read(path).unwrap()))
        .collect()
}

#[test]
fn everything_of_1x_is_taken_over_once() {
    let dir = old_folder(VERSION_30, &[WORK, STEPS]);
    let before = files(dir.path());
    let store = Store::open(dir.path()).unwrap();
    let count = store.import().unwrap().unwrap();
    assert_eq!(
        count,
        Imported {
            keys: 2,
            projects: 1,
            profiles: 2,
            sessions: 3,
            steps: 3,
            pictures: 3
        }
    );
    assert_eq!(files(dir.path()), before);

    assert_eq!(store.check_key("dbk_a_5ec2e7").unwrap().id, "k_a");
    assert_eq!(store.check_key("dbk_later_5ec2e7").unwrap().ends, i64::MAX);
    for gone in ["past", "out", "view", "app"] {
        let sent = format!("dbk_{gone}_5ec2e7");
        assert_eq!(store.check_key(&sent), Err(Error::Revoked), "{gone}");
        assert_eq!(store.key_hash(gone).unwrap(), None, "{gone}");
    }
    assert!(store.key_hash("a").unwrap().is_some());

    // Two workspaces had the same folder, and the same name of a profile and of an open session.
    let project = store.ensure_project("/code/shop", "").unwrap();
    assert_eq!(
        (
            project.id.as_str(),
            project.name.as_str(),
            project.remote.as_str()
        ),
        ("pj_b", "webshop", "https://git.example/webshop.git")
    );
    let name = |id| store.profile(id).unwrap().map(|p| p.name);
    assert_eq!(name("p_a").as_deref(), Some("mail"));
    assert_eq!(name("p_b").as_deref(), Some("mail (side)"));
    assert_eq!((name("p_t"), name("p_l")), (None, None));

    let live = store.session("s_live").unwrap().unwrap();
    assert_eq!(
        (live.state, live.name.as_deref()),
        (State::Asleep, Some("buy"))
    );
    assert_eq!(live.holder.project.as_deref(), Some("pj_b"));
    assert_eq!(
        (live.viewport.as_str(), live.motion.as_str()),
        (r#"{"width":800}"#, r#""reduced""#)
    );
    let (kept, _) = store.kept("s_live").unwrap().unwrap();
    assert_eq!(kept.tabs[0].url, "https://shop.example/");

    let slept = store.session("s_slept").unwrap().unwrap();
    assert_eq!(
        (slept.name.as_deref(), slept.keep),
        (Some("buy (side)"), true)
    );
    let (kept, at) = store.kept("s_slept").unwrap().unwrap();
    let tabs: Vec<_> = kept
        .tabs
        .iter()
        .map(|t| (t.title.as_str(), t.selected))
        .collect();
    assert_eq!(
        (tabs, at),
        (vec![("A", false), ("B", true), ("C", false)], 790)
    );
    assert_eq!(kept.tabs[1].scroll_y, 40.5);
    assert_eq!(kept.tabs[1].storage, [("k".to_owned(), "v".to_owned())]);

    let shut = store.session("s_shut").unwrap().unwrap();
    assert_eq!(
        (shut.state, shut.closed, shut.profile),
        (State::Closed, 750, None)
    );
    assert_eq!(store.session("s_gone").unwrap(), None);

    let page = store.steps("s_live", 1).unwrap();
    let texts: Vec<_> = page.steps.iter().map(|s| s.text.as_str()).collect();
    assert_eq!(
        texts,
        [
            "Open https://shop.example/",
            r#"Click button "Sign in""#,
            "Click"
        ]
    );
    assert_eq!((page.session.steps, page.session.failed), (3, 1));
    assert_eq!(page.session.sites, ["shop.example", "login.example"]);
    assert_eq!(page.session.picture.as_deref(), Some("s_live-p3"));
    assert_eq!(page.steps[1].area, Some([1.0, 2.0, 3.0, 4.0]));
    assert_eq!(page.steps[1].before, page.steps[0].after);
    assert_eq!(
        (page.steps[2].after.as_ref(), page.steps[2].error.is_some()),
        (None, true)
    );
    assert_eq!(page.steps[2].url, "https://login.example/");
    let picture = store.picture("s_live-p2").unwrap().unwrap();
    assert_eq!(picture.file, "replays/s_live/0001-a.jpg");
    let look = Look {
        find: "sign in",
        ..Look::default()
    };
    assert_eq!(store.history(look).unwrap().sessions.len(), 1);

    let open = store.open_sessions().unwrap();
    let current: Vec<_> = open.iter().filter(|s| s.current).collect();
    assert_eq!((current.len(), current[0].id.as_str()), (1, "s_live"));
    assert_eq!(current[0].holder.key, "k_a");

    // The files of 1.x are never handed out to be removed.
    assert_eq!(store.pictures_over(0).unwrap(), []);
    store.set_state("s_live", State::Closed, "").unwrap();
    assert!(store.delete_session("s_live").unwrap().is_empty());

    assert_eq!(store.import().unwrap(), None);
    drop(store);
    let store = Store::open(dir.path()).unwrap();
    assert_eq!(store.import().unwrap(), None);
    assert_eq!(files(dir.path()), before);
}

#[test]
fn an_older_version_is_read_or_named() {
    let dir = old_folder(VERSION_20, &[WORK]);
    let store = Store::open(dir.path()).unwrap();
    let count = store.import().unwrap().unwrap();
    assert_eq!((count.sessions, count.steps, count.profiles), (3, 0, 2));

    let older = old_folder(VERSION_20, &[WORK, "PRAGMA user_version = 12;"]);
    let store = Store::open(older.path()).unwrap();
    let error = store.import().unwrap_err().to_string();
    assert!(
        error.contains("version 12") && error.contains("1.6.1"),
        "{error}"
    );
}

#[test]
fn a_broken_old_database_leaves_a_new_empty_one() {
    // Broken in the middle: what was read before it is taken back.
    let half = old_folder(VERSION_30, &[WORK, "DROP TABLE replay_steps;"]);
    let noise = tempfile::tempdir().unwrap();
    fs::write(noise.path().join("durablebrowsers.db"), vec![7; 9000]).unwrap();
    for dir in [half, noise] {
        let store = Store::open(dir.path()).unwrap();
        let error = store.import().unwrap_err();
        assert!(matches!(&error, Error::Import(_)), "{error}");
        assert!(error.to_string().starts_with("nothing was taken over"));
        assert_eq!(store.keys().unwrap(), []);
        assert_eq!(store.projects().unwrap(), []);
        assert_eq!(store.profiles().unwrap(), []);
        assert_eq!(store.open_sessions().unwrap(), []);
        store.make_key("new").unwrap();
        // In use now: the old one is left alone from here on.
        assert_eq!(store.import().unwrap(), None);
    }
}

#[test]
fn without_1x_there_is_nothing_to_take_over() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(dir.path()).unwrap();
    assert_eq!(store.import().unwrap(), None);
}
