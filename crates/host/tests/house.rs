//! What a host does without any browser: no start succeeds here, because a file lies where the folders of the
//! browsers belong, so that nothing is ever started.

mod world;

use std::path::Path;
use std::time::Duration;

use host::{Host, Open, Times};
use page::Kind;
use store::{Done, Holder, Kept, KeptTab, NewSession, Settings, State, Store};
use world::{host, on, run, until};

struct Place {
    data: tempfile::TempDir,
    store: Store,
}

impl Place {
    fn new() -> Place {
        let data = tempfile::tempdir().unwrap();
        for folder in ["profiles", "pool"] {
            std::fs::write(data.path().join(folder), "").unwrap();
        }
        let store = Store::open(data.path()).unwrap();
        Place { data, store }
    }

    /// A session that sleeps, with its id.
    fn asleep(&self, new: NewSession, why: &str) -> String {
        let id = self.store.open_session(new).unwrap().id;
        self.store.set_state(&id, State::Asleep, why).unwrap();
        id
    }

    fn profile(&self, name: &str) -> String {
        self.store.ensure_profile(name).unwrap().id
    }

    fn start(self, times: Times) -> (tempfile::TempDir, Host) {
        self.store.flush();
        drop(self.store);
        let host = host(self.data.path(), &Settings::default(), times);
        (self.data, host)
    }
}

fn of(holder: Holder) -> NewSession {
    NewSession {
        holder,
        current: true,
        ..NewSession::default()
    }
}

/// Which session calls without an id go to.
async fn current(host: &Host, instance: &str) -> String {
    let closed = host.close(&run(instance), None, true).await;
    closed.unwrap().session
}

#[tokio::test]
async fn a_browser_that_does_not_start_changes_nothing() {
    let place = Place::new();
    let mine = place.asleep(of(run("one").holder), "nobody used it");
    let named = NewSession {
        name: Some("x".into()),
        ..NewSession::default()
    };
    let named = place.asleep(named, "nobody used it");
    let kept = Kept {
        tabs: vec![KeptTab {
            url: "https://shop.test/".into(),
            ..KeptTab::default()
        }],
        ..Kept::default()
    };
    place.store.save_kept(&named, kept.clone()).unwrap();
    place.profile("shop");
    let (_data, host) = place.start(Times::default());
    let store = host.store().clone();
    let _here = host.present("one");
    let me = run("one");
    let fork = Open {
        fork: true,
        ..on("shop")
    };
    let under_a_name = Open {
        name: Some("x".into()),
        ..fork.clone()
    };
    // The fork makes nothing; what the other makes is taken back; the one that has the name stays.
    for (open, count) in [(fork, 2), (on("shop"), 2), (under_a_name, 2)] {
        let error = host.open(&me, open.clone()).await.err().unwrap();
        assert_eq!(error.kind, Kind::Browser, "{error}");
        assert_eq!(store.open_sessions().unwrap().len(), count, "{open:?}");
        if open.name.is_none() {
            assert_eq!(current(&host, "one").await, mine, "{open:?}");
        }
    }
    let row = store.session(&named).unwrap().unwrap();
    assert_eq!(row.state, State::Asleep);
    assert_eq!(store.kept(&named).unwrap().unwrap().0, kept);

    // One that a call without a browser made waits for the next call.
    let two = run("two");
    assert!(host.turn(&two, None, true).await.is_err());
    let made = current(&host, "two").await;
    assert_ne!(made, mine);
    let row = store.session(&made).unwrap().unwrap();
    assert_eq!(row.state, State::Asleep);
    assert!(host.look().unwrap().1.is_empty());
}

#[tokio::test]
async fn nobody_takes_over_before_the_runs_that_are_there_have_said_so() {
    let place = Place::new();
    let on_profile = |place: &Place, name: &str| NewSession {
        profile: Some(place.profile(name)),
        current: false,
        ..of(run("one").holder)
    };
    let mine = place.asleep(of(run("one").holder), "the daemon ended");
    place.asleep(on_profile(&place, "shop"), "the daemon ended");
    let times = Times {
        greet: Duration::from_millis(600),
        ..Times::default()
    };
    let (_data, host) = place.start(times);
    let began = std::time::Instant::now();
    // The run that has it does not wait.
    assert_eq!(current(&host, "one").await, mine);
    assert!(began.elapsed() < Duration::from_millis(400));

    let two = run("two");
    let taking = tokio::spawn({
        let (host, two) = (host.clone(), two.clone());
        async move { host.close(&two, None, true).await }
    });
    let by_profile = tokio::spawn({
        let (host, two) = (host.clone(), two.clone());
        async move { host.open(&two, on("shop")).await.err().unwrap() }
    });
    tokio::time::sleep(Duration::from_millis(100)).await;
    let here = host.present("one");
    assert_eq!(taking.await.unwrap().unwrap_err().kind, Kind::NotFound);
    let error = by_profile.await.unwrap();
    assert!(error.text.contains("is in use by"), "{error}");

    // Later a run that ends leaves it to the next one at once.
    drop(here);
    let began = std::time::Instant::now();
    assert_eq!(current(&host, "two").await, mine);
    assert!(began.elapsed() < Duration::from_millis(400));
}

#[tokio::test]
async fn only_what_was_in_the_pool_before_is_removed() {
    let place = Place::new();
    let pool = place.data.path().join("pool");
    std::fs::remove_file(&pool).unwrap();
    std::fs::create_dir_all(pool.join("old")).unwrap();
    let (_data, _host) = place.start(Times::default());
    // Before anything else of the host runs, as the first browser of a call may.
    std::fs::create_dir_all(pool.join("new")).unwrap();
    until("the old one is gone", || !pool.join("old").exists()).await;
    tokio::time::sleep(Duration::from_millis(300)).await;
    assert!(pool.join("new").exists());
}

#[tokio::test]
async fn a_time_in_the_future_is_now() {
    let place = Place::new();
    let id = place.asleep(of(run("one").holder), "");
    let ahead = Done {
        session: id.clone(),
        at: store::now() + 86_400_000,
        ..Done::default()
    };
    place.store.call_done(ahead).unwrap();
    let (_data, host) = place.start(Times::default());
    until("it is now", || host.running().used <= store::now()).await;
}

#[tokio::test]
async fn the_oldest_downloads_go_when_the_disk_is_full() {
    const EACH: usize = 400 << 10;
    let place = Place::new();
    let id = place.asleep(of(run("one").holder), "");
    let sessions = place.data.path().join("sessions");
    let file = |name: &str, days: u64| {
        let path = sessions.join(name);
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(&path, vec![0; EACH]).unwrap();
        let at = std::time::SystemTime::now() - Duration::from_secs(days * 86_400);
        let file = std::fs::File::options().write(true).open(&path).unwrap();
        file.set_modified(at).unwrap();
        path
    };
    let closed = file("s_closed/downloads/a.bin", 3);
    let old = file(&format!("{id}/downloads/b.bin"), 2);
    let new = file(&format!("{id}/downloads/c.bin"), 1);
    // It is no download: the session may need it when it wakes.
    let upload = file(&format!("{id}/uploads/d.bin"), 9);
    let settings = Settings {
        disk: 1 << 20,
        ..Settings::default()
    };
    let _host = start_with(&place, &settings);
    until("the oldest are gone", || !closed.exists() && !old.exists()).await;
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert!(new.exists() && upload.exists());
}

fn start_with(place: &Place, settings: &Settings) -> Host {
    host(Path::new(place.data.path()), settings, Times::default())
}
