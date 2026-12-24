//! What an agent does, on the built program: the bridge, the daemon it starts and a real Chrome. Does nothing
//! without DURABLEBROWSERS_REAL_CHROME=1.

mod agent;

use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use agent::{Said, World, file};
use serde_json::json;

fn kill(pid: u32) {
    #[cfg(unix)]
    let done = std::process::Command::new("kill")
        .args(["-KILL", &pid.to_string()])
        .status();
    #[cfg(windows)]
    let done = std::process::Command::new("taskkill")
        .args(["/F", "/PID", &pid.to_string()])
        .stdout(std::process::Stdio::null())
        .status();
    assert!(done.expect("it runs").success(), "{pid}");
}

#[tokio::test(flavor = "multi_thread")]
async fn a_client_with_only_a_key_opens_no_files() {
    let Some(w) = World::new().await else { return };
    let root = w.project.path();
    let hello = file(root, "hello.txt", "hello");
    let mine = file(root, "dist/index.html", "<title>Mine</title>");
    file(root, "state.json", r#"{"cookies": [], "origins": []}"#);
    let mine = mine.to_string_lossy().replace('\\', "/");
    let mine = format!("file:///{}", mine.trim_start_matches('/'));
    let state = |said: &Said| {
        let words = said.text.split_whitespace();
        let mut files = words.filter(|w| w.contains("state-"));
        let file = files.next().expect("a file");
        file.trim_end_matches(',').to_string()
    };

    let mut a = w.agent();
    let page = a.does("navigate", json!({"url": "dist/index.html"}));
    assert!(page.text.contains("Mine"), "{}", page.text);
    let theirs = page.session();
    let others = state(&a.does("state", json!({"action": "export"})));

    let far = w.keyed();
    let page = far.does("navigate", json!({"url": w.at("/download")}));
    let own = page.session();
    far.does("click", json!({"ref": page.r("link report")}));
    far.may_not("downloads", json!({"id": "d1", "save": "."}));
    far.may_not("downloads", json!({"id": "d1", "save": "new.csv"}));
    for session in [&own, &theirs] {
        for (tool, args) in [
            ("upload", json!({"paths": ["hello.txt"]})),
            ("upload", json!({"paths": [hello]})),
            // It does not hear either that there is none.
            ("upload", json!({"paths": ["/nowhere/hello.txt"]})),
            ("screenshot", json!({"save": "new.jpg"})),
            ("render", json!({"dir": "dist"})),
            (
                "render",
                json!({"files": {"index.html": "x"}, "save": "new.jpg"}),
            ),
            ("navigate", json!({"url": mine})),
            ("tabs", json!({"action": "open", "url": mine})),
            ("pdf", json!({"url": mine})),
            ("state", json!({"action": "export", "file": "new.json"})),
            ("state", json!({"action": "import", "file": "state.json"})),
            ("state", json!({"action": "import", "file": others})),
        ] {
            let mut args = args;
            if session == &own || tool != "state" || args["file"] != others.as_str() {
                args["session"] = session.as_str().into();
                far.may_not(tool, args);
            }
        }
    }
    for new in ["new.csv", "new.jpg", "new.json", "report.csv"] {
        assert!(!root.join(new).exists(), "{new}");
    }

    // What is its own browser's goes on working.
    let kept = state(&far.does("state", json!({"action": "export"})));
    far.does("state", json!({"action": "import", "file": kept}));
    let page = far.does("navigate", json!({"url": w.at("/upload")}));
    let bytes = json!([{"name": "x.txt", "data": "aGVsbG8="}]);
    let give = json!({"ref": page.r("button File"), "files": bytes});
    assert!(far.does("upload", give).text.contains("x.txt"));

    // Taken over, a browser opens nothing more, until who may has it again.
    far.does("open", json!({"session": theirs}));
    far.may_not("navigate", json!({"url": mine}));
    a.does("open", json!({"session": theirs}));
    let page = a.does("navigate", json!({"url": "dist/index.html"}));
    assert!(page.text.contains("Mine"), "{}", page.text);
}

/// What a crash would lose is read a moment after a call.
fn settled() {
    std::thread::sleep(Duration::from_millis(2500));
}

#[tokio::test(flavor = "multi_thread")]
async fn an_agent_signs_in_and_comes_back_signed_in() {
    let Some(w) = World::new().await else { return };
    let mut a = w.agent();
    let began = Instant::now();
    let page = a.does("navigate", json!({"url": w.at("/login")}));
    println!("the first page after {:?}", began.elapsed());
    let filled = a.does(
        "fill",
        json!({"fields": [
            {"ref": page.r("textbox Username"), "value": "ada"},
            {"ref": page.r("textbox Password"), "value": "hunter22"},
            {"ref": page.r("checkbox Remember"), "value": "true"},
        ]}),
    );
    assert!(!filled.text.contains("hunter22"), "{}", filled.text);
    let done = a.does("click", json!({"ref": page.r("button Sign in")}));
    assert!(
        done.text.contains("(navigated)") && done.text.contains("Signed in as ada"),
        "{}",
        done.text
    );
    // The client is started again, as after a restart: the browser it left is there.
    a.leave();
    let mut a = w.agent();
    let page = a.does("snapshot", json!({}));
    assert!(page.text.contains("Signed in as ada"), "{}", page.text);
    let closed = a.does("close", json!({}));
    assert!(closed.text.contains("closed"));
    a.fails("snapshot", json!({}), "browser_navigate opens one");
}

#[tokio::test(flavor = "multi_thread")]
async fn whatever_breaks_the_next_call_works() {
    let Some(w) = World::new().await else { return };
    let mut a = w.agent();
    let shop = json!({"url": w.at("/login/submit?user=ada"), "profile": "shop"});
    a.does("open", shop);
    settled();

    kill(w.daemon());
    let page = a.does("snapshot", json!({}));
    assert!(
        page.text.contains("was started again") && page.text.contains("Signed in as ada"),
        "{}",
        page.text
    );

    settled();
    for pid in w.browsers() {
        kill(pid);
    }
    let page = a.does("find", json!({"text": "Signed in as ada"}));
    assert!(page.text.contains("heading"), "{}", page.text);

    // Another agent at work starts the next daemon before `stop` has looked again.
    let over = AtomicBool::new(false);
    std::thread::scope(|s| {
        s.spawn(|| {
            let mut busy = w.agent();
            while !over.load(Ordering::Relaxed) {
                busy.does("profiles", json!({}));
            }
        });
        std::thread::sleep(Duration::from_millis(500));
        let began = Instant::now();
        w.said(&["stop"]);
        over.store(true, Ordering::Relaxed);
        assert!(
            began.elapsed() < Duration::from_secs(20),
            "{:?}",
            began.elapsed()
        );
    });
    let page = a.does("navigate", json!({"url": w.at("/account")}));
    assert!(page.text.contains("Signed in as ada"), "{}", page.text);

    // The key is not known any more, as after a data folder that was put back from a backup.
    let keys = w.said(&["key", "ls"]);
    let id = keys.split_whitespace().next().expect("a key").to_string();
    let file = w.data().join("clients/claude-code.key");
    std::fs::write(&file, "dbk_none_of_this_daemon").expect("written");
    a.leave();
    let mut a = w.agent();
    a.does("navigate", json!({"url": w.at("/keys")}));
    let key = std::fs::read_to_string(&file).expect("a key");
    assert!(!key.contains("none_of_this"));
    a.does("close", json!({}));

    // One the owner took away stays away.
    w.said(&["key", "revoke", &id]);
    let last = w.said(&["key", "ls"]);
    let id = last.lines().find(|l| !l.contains("revoked")).expect("one");
    let id = id.split_whitespace().next().expect("its id").to_string();
    w.said(&["key", "revoke", &id]);
    a.fails("tabs", json!({}), "revoked");
}

#[tokio::test(flavor = "multi_thread")]
async fn a_page_that_hangs_holds_nobody_up() {
    let Some(w) = World::new().await else { return };
    let mut a = w.agent();
    let page = a.does("navigate", json!({"url": w.at("/session")}));
    let hangs = "setTimeout(() => { while (true) {} }, 30); 1";
    a.does("evaluate", json!({"expression": hangs}));
    let began = Instant::now();
    a.fails(
        "click",
        json!({"ref": page.r("button Middle")}),
        "does not answer",
    );
    let next = a.does("navigate", json!({"url": w.at("/keys")}));
    println!("on the next page after {:?}", began.elapsed());
    assert!(next.text.contains("Nothing pressed."));
    assert!(began.elapsed() < Duration::from_secs(15));

    // And one that is asked again, and not left.
    a.does("evaluate", json!({"expression": hangs}));
    let began = Instant::now();
    let read = a.does("snapshot", json!({}));
    println!("read again after {:?}", began.elapsed());
    assert!(read.text.contains("Type here"), "{}", read.text);
    assert!(began.elapsed() < Duration::from_secs(40));
}

#[tokio::test(flavor = "multi_thread")]
async fn subagents_work_side_by_side() {
    let Some(w) = World::new().await else { return };
    let mut a = w.agent();
    let open = |a: &mut agent::Agent, name: &str| {
        let said = a.does("open", json!({"new": true, "url": w.at("/session")}));
        let id = said.text.split(' ').next().expect("an id").to_string();
        assert!(
            said.text.contains(&format!("\"session\": \"{id}\"")),
            "{name}"
        );
        id
    };
    let ids: Vec<_> = (0..4).map(|n| open(&mut a, &n.to_string())).collect();
    let calls: Vec<_> = ids
        .iter()
        .enumerate()
        .map(|(n, id)| {
            let steps = json!([
                {"tool": "type", "args": {"ref": "e1", "text": format!("user {n}"), "submit": true}},
                {"tool": "find", "args": {"text": "Signed in as"}},
            ]);
            a.begin("batch", json!({"session": id, "steps": steps}))
        })
        .collect();
    for (n, call) in calls.into_iter().enumerate() {
        let said = a.end_of(call);
        assert!(
            said.text.contains(&format!("Signed in as user {n}")),
            "{}",
            said.text
        );
    }
    // Another client of the same project neither sees nor disturbs them.
    let mut b = w.agent();
    b.does("navigate", json!({"url": w.at("/session")}));
    let own = b.does("snapshot", json!({}));
    assert!(own.text.contains("Signed out"), "{}", own.text);
}

#[tokio::test(flavor = "multi_thread")]
async fn every_tool_does_its_work() {
    let Some(w) = World::new().await else { return };
    let mut a = w.agent();
    let has = |said: &agent::Said, words: &[&str]| {
        for word in words {
            assert!(said.text.contains(word), "{word:?} in:\n{}", said.text);
        }
    };
    let list = a.ask("tools/list", json!({}));
    let count = list["result"]["tools"].as_array().expect("tools").len();
    assert!(count >= 33, "{count} tools");

    let page = a.does(
        "open",
        json!({"url": w.at("/pointer"), "device": "iphone 15"}),
    );
    has(
        &a.does("viewport", json!({"device": "desktop"})),
        &["1440x900"],
    );
    let board = page.r("canvas Board");
    has(
        &a.does("click", json!({"ref": board, "x": 230, "y": 150})),
        &["Hit red at 230,150"],
    );
    let wheel = json!({"ref": board, "deltaY": -120, "modifiers": ["Control"]});
    has(&a.does("scroll", wheel), &["Zoom 1.25"]);
    let sort = json!({"from": page.r("Alpha"), "to": page.r("Gamma")});
    has(&a.does("drag", sort), &["Sorted: Beta, Gamma, Alpha"]);

    let page = a.does("navigate", json!({"url": w.at("/drag")}));
    let drop = json!({"from": page.r("Card"), "to": page.r("Done")});
    has(&a.does("drag", drop), &["Card dropped on Done."]);
    let help = json!({"ref": page.r("button Help")});
    has(&a.does("hover", help), &["Opens the manual"]);

    let page = a.does("navigate", json!({"url": w.at("/form")}));
    let country = json!({"ref": page.r("combobox Country"), "values": ["Germany"]});
    has(&a.does("select", country), &["Germany"]);
    let name = json!({"ref": page.r("textbox Name"), "text": "Ada"});
    has(&a.does("type", name), &["Ada"]);
    has(&a.does("press", json!({"key": "Tab"})), &["pressed Tab"]);

    file(w.project.path(), "hello.txt", "hello from a file\n");
    let page = a.does("navigate", json!({"url": w.at("/upload")}));
    let give = json!({"ref": page.r("button File"), "paths": ["hello.txt"]});
    has(&a.does("upload", give), &["hello.txt"]);
    let send = json!({"ref": page.r("button Upload")});
    has(&a.does("click", send), &["Received hello.txt, 18 bytes"]);

    let page = a.does("navigate", json!({"url": w.at("/download")}));
    let click = a.does("click", json!({"ref": page.r("link report")}));
    has(&click, &["a download started: \"report.csv\""]);
    a.does("downloads", json!({"id": "d1", "save": "report.csv"}));
    let saved = std::fs::read_to_string(w.project.path().join("report.csv"));
    assert_eq!(saved.expect("it was saved"), fixture::CSV);
    let mine = file(w.project.path(), "report.csv", "mine");
    let beside = a.does("downloads", json!({"id": "d1", "save": "."}));
    has(&beside, &["report (2).csv"]);
    assert_eq!(std::fs::read_to_string(mine).expect("it is there"), "mine");

    let page = a.does("navigate", json!({"url": w.at("/popup")}));
    let click = a.does("click", json!({"ref": page.r("button pop-up")}));
    has(
        &click,
        &[
            "a new tab opened: t2 \"Pop-up child\" http",
            "browser_tabs {",
        ],
    );
    has(&a.does("tabs", json!({})), &["Pop-up child"]);
    has(
        &a.does("tabs", json!({"action": "close", "tab": "t2"})),
        &["closed t2"],
    );

    let page = a.does("navigate", json!({"url": w.at("/dialog")}));
    let click = a.does("click", json!({"ref": page.r("button confirm")}));
    has(&click, &["a dialog is open"]);
    has(&a.does("dialog", json!({"accept": true})), &["accepted"]);

    a.does("navigate", json!({"url": w.at("/wait")}));
    has(&a.does("wait", json!({"gone": "Loading"})), &["waited"]);
    a.does("navigate", json!({"url": w.at("/captions")}));
    has(
        &a.does("transcript", json!({})),
        &["Builds are slow because of links."],
    );
    let page = a.does("navigate", json!({"url": w.at("/motion")}));
    let open = json!({"ref": page.r("button menu"), "do": "click"});
    let strip = a.does("animation", open);
    has(&strip, &["animation grow"]);
    assert_eq!(strip.pictures, 1);

    a.does("navigate", json!({"url": w.at("/broken")}));
    a.does("wait", json!({"text": "could not be loaded"}));
    has(
        &a.does("console", json!({"level": "error"})),
        &["orders: the server answered 500"],
    );
    let failed = a.does("network", json!({"status": "5xx"}));
    has(&failed, &["/broken/data"]);
    let number = failed.text.split('#').nth(1).expect("its number");
    let number: u32 = number
        .split(' ')
        .next()
        .and_then(|n| n.parse().ok())
        .expect("a number");
    has(
        &a.does("network", json!({"id": number})),
        &["the order service is down"],
    );

    a.does("navigate", json!({"url": w.at("/article")}));
    has(
        &a.does("read", json!({})),
        &["A build is **slow**", "| test | 112 |"],
    );
    has(
        &a.does("pdf", json!({"url": w.at("/pdf/report.pdf")})),
        &["Quarterly report", "2 pages"],
    );

    let html = "<title>Mine</title><h1>Shown</h1><script src=no.js></script>";
    file(w.project.path(), "dist/index.html", html);
    let shown = a.does(
        "render",
        json!({"dir": "dist", "width": 600, "height": 300}),
    );
    has(&shown, &["/no.js: 404"]);
    assert_eq!(shown.pictures, 1);
    has(
        &a.does("navigate", json!({"url": "dist/index.html"})),
        &["heading \"Shown\""],
    );
    a.fails("navigate", json!({"url": "file:///etc/passwd"}), "");
    let start = a.does("navigate", json!({"url": w.at("/watch?after=800")}));
    has(&start, &["Building"]);
    let watch = json!({"text": "Build finished", "every": 0.3, "limit": 20});
    let watch = a.does("watch", watch);
    let id = watch
        .text
        .split("watch ")
        .nth(1)
        .and_then(|t| t.split(' ').next());
    let end = a.does("watch", json!({"id": id.expect("its id")}));
    has(&end, &["Build finished"]);

    // A watch does not hold up what comes after it.
    a.does("watch", json!({"text": "never there", "limit": 600}));
    let began = Instant::now();
    has(&a.does("snapshot", json!({})), &["ended for this call"]);
    assert!(began.elapsed() < Duration::from_secs(8));

    let two = json!({"devices": ["desktop", "iphone 15"], "save": "two.jpg"});
    assert_eq!(a.does("screenshot", two).pictures, 1);
    assert!(w.project.path().join("two.jpg").is_file());
    let cookie = json!({"name": "a", "value": "b", "url": w.at("/")});
    a.does("cookies", json!({"action": "set", "cookies": [cookie]}));
    a.does("state", json!({"action": "export", "file": "login.json"}));
    a.does("cookies", json!({"action": "clear", "all": true}));
    has(&a.does("cookies", json!({})), &["0 cookies"]);
    a.does("state", json!({"action": "import", "file": "login.json"}));
    has(
        &a.does("cookies", json!({"values": true})),
        &["value \"b\""],
    );

    a.does("open", json!({"profile": "work", "new": true}));
    has(&a.does("profiles", json!({})), &["work"]);
    a.fails(
        "navigate",
        json!({"url": "http://127.0.0.1:1"}),
        "could not open",
    );
    a.fails("nonsense", json!({}), "There is no tool");

    // The owner's side of it.
    let failures = w.said(&["stats"]);
    assert!(failures.contains("navigate"), "{failures}");
    assert!(w.said(&["status"]).contains("browsers run"));
}
