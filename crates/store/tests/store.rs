use std::path::Path;

use store::{
    Done, Error, Holder, Kept, KeptTab, LogKind, NewSession, NewStep, Secret, State, Store, key_id,
    now,
};

fn open() -> (tempfile::TempDir, Store) {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(dir.path()).unwrap();
    (dir, store)
}

fn named(name: &str) -> NewSession {
    NewSession {
        name: Some(name.into()),
        ..NewSession::default()
    }
}

fn holder(run: &str) -> Holder {
    Holder {
        key: "k_a".into(),
        label: "main".into(),
        agent: "claude-code".into(),
        instance: run.into(),
        ..Holder::default()
    }
}

fn click(session: &str, at: i64) -> Done {
    Done {
        session: session.into(),
        at,
        step: Some(NewStep {
            at,
            tool: "browser_click".into(),
            text: "Click".into(),
            ..NewStep::default()
        }),
        ..Done::default()
    }
}

#[test]
fn marks_stay_with_the_session_and_not_with_its_profile() {
    let (dir, store) = open();
    let profile = store.ensure_profile("shop").unwrap();
    let on = NewSession {
        profile: Some(profile.id.clone()),
        ..NewSession::default()
    };
    let first = store.open_session(on.clone()).unwrap();
    assert_eq!(store.marks(&first.id).unwrap(), "");
    store.set_marks(&first.id, "filled").unwrap();
    drop(store);

    let store = Store::open(dir.path()).unwrap();
    assert_eq!(store.marks(&first.id).unwrap(), "filled");
    store.set_state(&first.id, State::Closed, "").unwrap();
    let next = store.open_session(on).unwrap();
    assert_eq!(store.marks(&next.id).unwrap(), "");
    assert_eq!(store.marks("s_none"), Err(Error::NotFound("session")));
    assert_eq!(
        store.set_marks("s_none", ""),
        Err(Error::NotFound("session"))
    );
}

#[test]
fn logins_wait_with_a_profile_for_its_next_browser() {
    let (_dir, store) = open();
    let profile = store.ensure_profile("shop").unwrap().id;
    let kept = || store.profile_logins(&profile).unwrap();
    assert!(kept().is_null());
    let logins = serde_json::json!({"cookies": [{"name": "sid"}]});
    store.set_profile_logins(&profile, &logins).unwrap();
    assert_eq!(kept(), logins);
    store
        .set_profile_logins(&profile, &serde_json::Value::Null)
        .unwrap();
    assert!(kept().is_null());

    // The next one runs already: what comes now is older than what it has.
    let on = NewSession {
        profile: Some(profile.clone()),
        ..NewSession::default()
    };
    let next = store.open_session(on).unwrap();
    store.set_state(&next.id, State::Live, "").unwrap();
    store.set_profile_logins(&profile, &logins).unwrap();
    assert!(kept().is_null());
}

#[test]
fn a_closed_session_stays_closed() {
    let (_dir, store) = open();
    let id = store.open_session(NewSession::default()).unwrap().id;
    store.set_state(&id, State::Closed, "done").unwrap();
    for state in [State::Starting, State::Live, State::Asleep] {
        assert_eq!(
            store.set_state(&id, state, ""),
            Err(Error::NotFound("open session"))
        );
    }
    assert_eq!(store.session(&id).unwrap().unwrap().why, "done");
}

#[test]
fn a_profile_and_a_name_belong_to_one_open_session() {
    let (_dir, store) = open();
    let profile = store.ensure_profile("shop").unwrap();
    assert_eq!(store.ensure_profile("shop").unwrap(), profile);
    let on = NewSession {
        profile: Some(profile.id.clone()),
        ..named("buy")
    };
    let first = store.open_session(on.clone()).unwrap();
    assert_eq!((first.state, first.id.len()), (State::Starting, 8));

    let second = NewSession {
        name: None,
        ..on.clone()
    };
    assert_eq!(store.open_session(second), Err(Error::ProfileInUse));
    assert_eq!(store.open_session(named("buy")), Err(Error::NameTaken));
    assert_eq!(store.delete_profile(&profile.id), Err(Error::ProfileInUse));
    let other = store.open_session(NewSession::default()).unwrap();
    assert_eq!(
        store.set_name(&other.id, Some("buy")),
        Err(Error::NameTaken)
    );

    assert_eq!(store.session_by_name("buy").unwrap().unwrap().id, first.id);
    assert_eq!(
        store.session_on_profile(&profile.id).unwrap().unwrap().id,
        first.id
    );
    store.set_state(&first.id, State::Closed, "done").unwrap();
    assert_eq!(store.session_by_name("buy").unwrap(), None);
    let again = store.open_session(on).unwrap();
    // The one that is closed cannot come back to a profile and a name that are in use again.
    assert!(store.set_state(&first.id, State::Live, "").is_err());
    assert_eq!(store.open_sessions().unwrap().len(), 2);
    assert_ne!(again.id, first.id);
}

#[test]
fn a_profile_goes_through_the_trash() {
    let (_dir, store) = open();
    let old = store.ensure_profile("shop").unwrap();
    assert_eq!(
        store.purge_profile(&old.id),
        Err(Error::NotFound("deleted profile"))
    );
    store.delete_profile(&old.id).unwrap();
    let new = store.ensure_profile("shop").unwrap();
    assert_ne!(new.id, old.id);
    let mail = store.ensure_profile("mail").unwrap();
    assert_eq!(
        store.rename_profile(&mail.id, "shop"),
        Err(Error::NameTaken)
    );
    store.rename_profile(&mail.id, "post").unwrap();
    assert_eq!(store.profiles().unwrap().len(), 2);
    let deleted = store.profiles_deleted_before(now() + 1).unwrap();
    assert_eq!(deleted[0].id, old.id);
    store.purge_profile(&old.id).unwrap();
    assert_eq!(store.profile(&old.id).unwrap(), None);
}

#[test]
fn a_read_sees_the_call_before_it() {
    let (_dir, store) = open();
    let profile = store.ensure_profile("shop").unwrap();
    let project = store.ensure_project("/code/shop/", "").unwrap();
    let session = store
        .open_session(NewSession {
            profile: Some(profile.id.clone()),
            holder: Holder {
                project: Some(project.id.clone()),
                ..holder("run 1")
            },
            ..NewSession::default()
        })
        .unwrap();
    let at = now() + 5000;
    for n in 1..=200 {
        let picture = store.new_picture(&session.id, 10).unwrap();
        let mut done = click(&session.id, at + n);
        done.page = Some((format!("https://me:pw@s{n}.example/"), format!("Page {n}")));
        let step = done.step.as_mut().unwrap();
        step.after = Some(picture.id.clone());
        step.area = Some([1.0, 2.5, 3.0, 4.0]);
        if n % 10 == 0 {
            step.error = Some("covered".into());
            step.kind = "covered".into();
        }
        assert_eq!(i64::from(store.call_done(done).unwrap()), n);
        let read = store.session(&session.id).unwrap().unwrap();
        assert_eq!((read.used, read.title), (at + n, format!("Page {n}")));
        assert_eq!(read.url, format!("https://s{n}.example/"));
        assert_eq!(store.picture(&picture.id).unwrap().unwrap(), picture);
    }
    let page = store.steps(&session.id, 1).unwrap();
    assert_eq!((page.steps.len(), page.next), (100, Some(101)));
    assert_eq!((page.session.steps, page.session.failed), (200, 20));
    assert_eq!(page.session.sites.len(), 5);
    assert_eq!(page.session.sites[0], "s1.example");
    assert_eq!(page.session.picture, Some(format!("{}-p200", session.id)));
    assert_eq!(page.session.profile.as_deref(), Some("shop"));
    let rest = store.steps(&session.id, 101).unwrap();
    assert_eq!((rest.steps.len(), rest.next), (100, None));
    let failures = store.failures(0).unwrap();
    assert_eq!((failures.len(), failures[0].count), (1, 20));
    assert_eq!(store.profile(&profile.id).unwrap().unwrap().used, at + 200);
    let projects = store.projects().unwrap();
    assert_eq!((projects[0].sessions, projects[0].last), (1, at + 200));

    // The answer of the view's routes.
    let json = serde_json::to_value(&page).unwrap();
    assert_eq!(
        json["steps"][0]["box"],
        serde_json::json!([1.0, 2.5, 3.0, 4.0])
    );
    assert_eq!(json["session"]["state"], "open");
    let project_json = serde_json::to_value(&projects[0]).unwrap();
    assert_eq!(project_json["path"], "/code/shop");
}

#[test]
fn one_run_of_a_program_has_one_current_session() {
    let (_dir, store) = open();
    let new = |run: &str| NewSession {
        holder: holder(run),
        current: true,
        ..NewSession::default()
    };
    let current = |store: &Store| {
        let mut ids: Vec<_> = store.open_sessions().unwrap();
        ids.retain(|s| s.current);
        ids.into_iter()
            .map(|s| (s.id, s.holder.instance))
            .collect::<std::collections::BTreeSet<_>>()
    };
    let first = store.open_session(new("run 1")).unwrap();
    let other = store.open_session(new("run 2")).unwrap();
    assert!(first.current && first.holder.is_like(&other.holder));
    let second = store.open_session(new("run 1")).unwrap();
    let is = |id: &str, run: &str| (id.to_string(), run.to_string());
    assert_eq!(
        current(&store),
        [is(&other.id, "run 2"), is(&second.id, "run 1")].into()
    );
    store.set_holder(&first.id, &holder("run 2")).unwrap();
    assert_eq!(
        current(&store),
        [is(&first.id, "run 2"), is(&second.id, "run 1")].into()
    );
    store.set_state(&second.id, State::Asleep, "idle").unwrap();
    store.set_state(&first.id, State::Closed, "").unwrap();
    assert_eq!(current(&store), [is(&second.id, "run 1")].into());
}

#[test]
fn a_call_that_cannot_be_written_leaves_the_others() {
    let (_dir, store) = open();
    let session = store.open_session(NewSession::default()).unwrap().id;
    let mut lost = click("s_nobody", 1);
    lost.step = None;
    store.call_done(click(&session, now() + 1)).unwrap();
    store.call_done(lost).unwrap();
    store.call_done(click(&session, now() + 2)).unwrap();
    assert_eq!(store.steps(&session, 1).unwrap().steps.len(), 2);
    assert_eq!(
        store.call_done(click("s_nobody", 1)),
        Err(Error::NotFound("session"))
    );
}

#[test]
fn a_store_that_is_dropped_at_once_has_written_everything() {
    let dir = tempfile::tempdir().unwrap();
    let session = {
        let store = Store::open(dir.path()).unwrap();
        let session = store.open_session(NewSession::default()).unwrap().id;
        for n in 0..500 {
            store.call_done(click(&session, now() + n)).unwrap();
        }
        session
    };
    let store = Store::open(dir.path()).unwrap();
    assert_eq!(store.steps(&session, 1).unwrap().session.steps, 500);
    // The numbers go on.
    assert_eq!(store.call_done(click(&session, now())).unwrap(), 501);
}

#[test]
fn pictures_go_when_there_are_too_many() {
    let (_dir, store) = open();
    let session = store.open_session(NewSession::default()).unwrap().id;
    let made: Vec<_> = (0..5)
        .map(|_| {
            let picture = store.new_picture(&session, 100).unwrap();
            let mut done = click(&session, now());
            done.step.as_mut().unwrap().after = Some(picture.id.clone());
            store.call_done(done).unwrap();
            picture
        })
        .collect();
    assert_eq!(store.picture_bytes().unwrap(), 500);
    assert_eq!(store.pictures_over(500).unwrap(), []);
    assert_eq!(store.pictures_over(250).unwrap(), made[..3]);
    assert_eq!(store.pictures_before(now() + 1).unwrap().len(), 5);
    store.delete_pictures(&made).unwrap();
    let page = store.steps(&session, 1).unwrap();
    assert_eq!(
        (page.session.picture, page.steps[0].after.clone()),
        (None, None)
    );
    drop(store);

    // A picture never gets the id of one that is gone.
    let store = Store::open(_dir.path()).unwrap();
    let next = store.new_picture(&session, 1).unwrap();
    assert_eq!(next.id, format!("{session}-p6"));
    store.set_state(&session, State::Closed, "").unwrap();
    assert_eq!(store.closed_before(now() + 1).unwrap().len(), 1);
    assert_eq!(store.delete_session(&session).unwrap(), [next.file]);
    assert_eq!(store.session(&session).unwrap(), None);
    assert_eq!(store.picture_bytes().unwrap(), 0);
}

#[test]
fn what_a_session_is_woken_from_is_kept_until_it_closes() {
    let (_dir, store) = open();
    let session = store.open_session(NewSession::default()).unwrap().id;
    let mut kept = Kept {
        tabs: vec![KeptTab {
            url: "https://a:b@shop.example/".into(),
            selected: true,
            scroll_y: 120.5,
            storage: vec![("k".into(), "v".into())],
            ..KeptTab::default()
        }],
        logins: serde_json::json!({"cookies": [{"name": "sid", "secure": true}]}),
    };
    store.save_kept(&session, kept.clone()).unwrap();
    store.set_state(&session, State::Asleep, "idle").unwrap();
    kept.tabs[0].url = "https://shop.example/".into();
    assert_eq!(store.kept(&session).unwrap().unwrap().0, kept);
    assert_eq!(store.asleep_before(now() + 1).unwrap().len(), 1);
    assert_eq!(
        store.delete_session(&session),
        Err(Error::NotFound("closed session"))
    );
    store.set_state(&session, State::Closed, "").unwrap();
    assert_eq!(store.kept(&session).unwrap(), None);
}

#[test]
fn a_key_works_until_it_is_revoked() {
    let (_dir, store) = open();
    let (key, text) = store.make_key("claude-code").unwrap();
    assert_eq!(key_id(&text), Some(key.id.clone()));
    assert_eq!(store.check_key(&format!("{text}\n")).unwrap().id, key.id);
    assert_ne!(store.keys().unwrap()[0].used, 0);
    let mut wrong = text.clone();
    wrong.pop();
    for sent in ["", "dbk_", "dbk_x_y", wrong.as_str(), &text[4..]] {
        assert_eq!(store.check_key(sent), Err(Error::BadKey), "{sent}");
    }
    store.revoke_key(&key.id).unwrap();
    assert_eq!(store.check_key(&text), Err(Error::Revoked));
    assert_eq!(store.revoke_key(&key.id), Err(Error::NotFound("key")));
}

#[test]
fn a_key_that_has_ended_is_a_revoked_one() {
    let (dir, store) = open();
    let (key, text) = store.make_key("claude-code").unwrap();
    let db = rusqlite::Connection::open(dir.path().join("browsers.db")).unwrap();
    db.execute("UPDATE keys SET ends = 5", []).unwrap();
    assert_eq!(store.check_key(&text), Err(Error::Revoked));
    assert_eq!(store.check_key(&text[..text.len() - 1]), Err(Error::BadKey));
    let id = key.id.trim_start_matches("k_");
    assert_eq!(store.key_hash(id).unwrap(), None);
}

#[test]
fn projects_log_and_secrets() {
    let (_dir, store) = open();
    let first = store.ensure_project("/code/a", "").unwrap();
    let named = store
        .ensure_project("/code/a", "https://me:pw@git.example/team/shop.git")
        .unwrap();
    assert_eq!((named.id == first.id, named.name.as_str()), (true, "shop"));
    assert_eq!(named.remote, "https://git.example/team/shop.git");
    assert_eq!(store.ensure_project("/code/a", "").unwrap(), named);
    assert_eq!(store.project(&first.id).unwrap(), Some(named));

    for n in 0..5 {
        store.log(LogKind::Repair, "s_a", "", &format!("line {n}"));
    }
    let page = store.log_lines(None, 2).unwrap();
    assert_eq!(
        (page[0].text.as_str(), page[0].kind.as_str()),
        ("line 4", "repair")
    );
    assert_eq!(store.log_lines(Some(page[1].id), 9).unwrap().len(), 3);
    store.trim_log(now() + 1).unwrap();
    assert_eq!(store.log_lines(None, 9).unwrap(), []);

    let made = store.change_secret("shop", |old| {
        assert_eq!(old, None);
        Ok::<_, ()>(Secret {
            sites: vec!["shop.example".into()],
            kind: "password".into(),
            seal: "file".into(),
            value: Some(vec![1, 2]),
            ..Secret::default()
        })
    });
    let (first, new) = made.unwrap().unwrap();
    assert!(new && first.name == "shop" && first.created != 0);
    store.secret_used("shop");
    let changed = store.change_secret("shop", |old| {
        let mut next = old.cloned().ok_or("it is gone")?;
        next.code = Some(vec![3]);
        Ok::<_, &str>(next)
    });
    let (secret, new) = changed.unwrap().unwrap();
    assert_eq!((secret.used != 0, new), (true, false));
    assert_eq!(secret.value, Some(vec![1, 2]));
    let refused = store.change_secret("shop", |_| Err::<Secret, _>("no"));
    assert_eq!(refused.unwrap(), Err("no"));
    let other = store.change_secret("shop", |old| {
        Ok::<_, ()>(Secret {
            kind: "other".into(),
            ..old.cloned().unwrap()
        })
    });
    assert!(matches!(other, Err(Error::Database(_))));
    assert_eq!(store.secret("shop").unwrap(), Some(secret));
    assert_eq!(store.secrets().unwrap().len(), 1);
    store.delete_secret("shop").unwrap();
    assert_eq!(store.secret("shop").unwrap(), None);
}

#[test]
fn a_database_of_a_newer_program_is_refused() {
    let dir = tempfile::tempdir().unwrap();
    drop(Store::open(dir.path()).unwrap());
    set_version(dir.path(), 99);
    assert!(matches!(
        Store::open(dir.path()),
        Err(Error::Newer { found: 99, .. })
    ));
}

fn set_version(dir: &Path, version: i64) {
    rusqlite::Connection::open(dir.join("browsers.db"))
        .unwrap()
        .pragma_update(None, "user_version", version)
        .unwrap();
}
