//! Stored secrets on a real Chrome, through the tools as an agent calls them. Does nothing without
//! DURABLEBROWSERS_REAL_CHROME=1.

use std::net::SocketAddr;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use base64::prelude::{BASE64_STANDARD as STANDARD, Engine};
use fixture::Site;
use host::{Caller, Config, Host, Times};
use secrets::{Change, ValueKind};
use serde_json::{Value, json};
use store::{Holder, Settings, Store};
use tools::{Answer, Tools};

const USER: &str = "maximilian";
/// Its characters are escaped differently in an address, in HTML and in JSON.
const PASSWORD: &str = r#"Zq8/Kp2"=&Wm7#x"#;

struct Agent {
    tools: Tools,
    caller: Caller,
    site: Site,
    /// Everything that was answered since the last look.
    said: Vec<String>,
    data: tempfile::TempDir,
    project: tempfile::TempDir,
}

fn tools(data: &Path) -> Tools {
    let extra = std::env::var("DURABLEBROWSERS_TEST_CHROME_ARGS").unwrap_or_default();
    let host = Host::new(Config {
        data: data.to_path_buf(),
        store: Arc::new(Store::open(data).unwrap()),
        settings: Settings::default(),
        chrome_args: extra.split_whitespace().map(str::to_string).collect(),
        daemon: SocketAddr::from(([127, 0, 0, 1], 4330)),
        times: Times::default(),
    });
    Tools::new(host.unwrap())
}

impl Agent {
    /// With a user name and a password stored for the test site; `None` when no real browser is wanted.
    async fn start() -> Option<Agent> {
        std::env::var_os("DURABLEBROWSERS_REAL_CHROME")?;
        let data = tempfile::tempdir().unwrap();
        let project = tempfile::tempdir().unwrap();
        let site = Site::start().await;
        let tools = tools(data.path());
        let host = site.url().replace("http://", "");
        for (name, value, kind) in [
            ("shop-user", USER, ValueKind::Text),
            ("shop", PASSWORD, ValueKind::Password),
        ] {
            let change = Change {
                sites: Some(vec![host.clone()]),
                value: Some(value.into()),
                kind: Some(kind),
                ..Change::default()
            };
            tools.host().secrets().set(name, change).unwrap();
        }
        let path = project.path().to_str().unwrap();
        let shop = tools.host().store().ensure_project(path, "").unwrap();
        Some(Agent {
            tools,
            caller: Caller {
                holder: Holder {
                    key: "k_a".into(),
                    instance: "one".into(),
                    ..Holder::default()
                },
                project: Some(shop),
                files: true,
            },
            site,
            said: vec![],
            data,
            project,
        })
    }

    async fn call(&mut self, tool: &str, args: Value) -> Answer {
        let name = format!("browser_{tool}");
        let answer = self.tools.call(&self.caller, &name, args).await;
        println!("> {tool}\n{}", answer.text);
        self.said.push(format!("{tool}: {}", answer.text));
        answer
    }

    async fn ok(&mut self, tool: &str, args: Value) -> String {
        let answer = self.call(tool, args).await;
        assert!(!answer.failed, "{tool}: {}", answer.text);
        answer.text
    }

    async fn refused(&mut self, tool: &str, args: Value) -> String {
        let answer = self.call(tool, args).await;
        assert!(answer.failed, "{tool}: {}", answer.text);
        assert!(answer.pictures.is_empty());
        answer.text
    }

    async fn go(&mut self, path: &str) {
        let url = format!("{}{path}", self.site.url());
        self.ok("navigate", json!({"url": url})).await;
    }

    /// The ref of the first line of the page that has a text.
    async fn at(&mut self, text: &str) -> String {
        let page = self.ok("snapshot", json!({})).await;
        let line = page.lines().find(|l| l.contains(text)).expect(text);
        let (_, after) = line.split_once("[ref=").expect(line);
        after.split_once(']').unwrap().0.to_string()
    }

    async fn fill(&mut self, field: &str, secret: &str) -> String {
        let r = self.at(field).await;
        self.ok("fill_secret", json!({"ref": r, "secret": secret}))
            .await
    }

    /// Nothing that was answered or written down has the password, in any spelling of it.
    fn assert_untold(&mut self) {
        let store = self.tools.host().store();
        store.flush();
        let mut said = std::mem::take(&mut self.said);
        for session in store.open_sessions().unwrap() {
            said.push(format!(
                "History: {:?}",
                store.steps(&session.id, 0).unwrap()
            ));
        }
        for text in said {
            // The last one is the first in base64.
            for part in ["Zq8", "Kp2", "Wm7", "WnE4"] {
                assert!(!text.contains(part), "{part} in {text}");
            }
        }
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn an_agent_signs_in_with_a_password_it_never_sees() {
    let Some(mut a) = Agent::start().await else {
        return;
    };
    // By an address that has the password in it, and by one that sends it away again.
    for (path, done) in [("/login/get", "Welcome"), ("/login", "Signed in as ••••")] {
        a.go(path).await;
        let wrong = a.at("textbox \"Username\"").await;
        let said = a
            .refused("fill_secret", json!({"ref": wrong, "secret": "shop"}))
            .await;
        assert!(said.contains("only into a password field"), "{said}");
        let said = a.fill("textbox \"Username\"", "shop-user").await;
        assert!(
            said.contains("filled the secret shop-user into textbox \"Username\""),
            "{said}"
        );
        let said = a.refused("screenshot", json!({})).await;
        assert!(said.contains("browser_snapshot"), "{said}");
        a.fill("textbox \"Password\"", "shop").await;
        let page = a.ok("snapshot", json!({})).await;
        assert!(page.contains("textbox \"Password\"") && page.contains("••••"));
        let button = a.at("button \"Sign in\"").await;
        a.ok("click", json!({"ref": button})).await;
        let page = a.ok("snapshot", json!({})).await;
        assert!(page.contains(done), "{page}");
    }
    let sent = a.site.requests();
    let sent = sent.iter().filter(|r| r.path == "/login/submit").count();
    assert_eq!(sent, 1);

    // The page shows the user name, which may be read on the screen.
    let shot = a.ok("screenshot", json!({})).await;
    assert!(shot.contains("Account"));
    a.ok("console", json!({"since": 0})).await;
    let network = a.ok("network", json!({"since": 0})).await;
    assert!(network.contains("/login/submit") && network.contains("pass=••••"));
    for id in 1..8 {
        a.call("network", json!({"id": id})).await;
    }
    let said = a.refused("evaluate", json!({"expression": "1"})).await;
    assert!(said.contains("browser_open"), "{said}");
    let cookies = a.ok("cookies", json!({})).await;
    assert!(cookies.contains("user · 127.0.0.1"), "{cookies}");
    for (tool, args) in [
        ("cookies", json!({"values": true})),
        ("state", json!({"action": "export"})),
        ("state", json!({"action": "export", "inline": true})),
    ] {
        let said = a.refused(tool, args).await;
        assert!(said.contains("a stored secret was filled"), "{said}");
    }
    a.ok("read", json!({})).await;
    a.go("/article").await;
    a.ok("screenshot", json!({})).await;
    a.assert_untold();
    let used = a.tools.host().secrets().list().unwrap();
    assert!(used.iter().all(|s| s.used > 0));
    a.tools.host().stop().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_fill_is_refused_with_the_way_on() {
    let Some(mut a) = Agent::start().await else {
        return;
    };
    // The same server under another name is another site.
    let other = format!("{}/login", a.site.other_site());
    a.ok("navigate", json!({"url": other})).await;
    let r = a.at("textbox \"Password\"").await;
    let said = a
        .refused("fill_secret", json!({"ref": r, "secret": "shop"}))
        .await;
    assert!(
        said.contains("It goes only to 127.0.0.1:")
            && said.contains("`durablebrowsers secret set NAME --site HOST`"),
        "{said}"
    );
    let said = a
        .refused("fill_secret", json!({"ref": r, "name": "nope"}))
        .await;
    assert!(said.contains("There are: shop, shop-user"), "{said}");
    let said = a
        .refused(
            "fill_secret",
            json!({"ref": r, "secret": "shop", "code": true}),
        )
        .await;
    assert!(said.contains("no seed of one-time codes"), "{said}");
    // Nothing was filled: scripts still run, and end it.
    a.ok("evaluate", json!({"expression": "1 + 1"})).await;
    a.go("/login").await;
    let r = a.at("textbox \"Password\"").await;
    let said = a
        .refused("fill_secret", json!({"ref": r, "secret": "shop"}))
        .await;
    assert!(
        said.contains("browser_evaluate ran") && said.contains("browser_open"),
        "{said}"
    );
    a.assert_untold();
    a.tools.host().stop().await;
}

/// It stays with the browser over a sleep and another daemon, and goes along into a fork. Another browser on
/// the profile, or on a copy of it, starts without.
#[tokio::test(flavor = "multi_thread")]
async fn what_was_filled_is_not_forgotten_with_the_browser() {
    let Some(mut a) = Agent::start().await else {
        return;
    };
    a.ok("open", json!({"profile": "shop"})).await;
    a.go("/login/get").await;
    a.fill("textbox \"Username\"", "shop-user").await;
    a.fill("textbox \"Password\"", "shop").await;
    let button = a.at("button \"Sign in\"").await;
    a.ok("click", json!({"ref": button})).await;

    a.ok("close", json!({"keep": true})).await;
    let page = a.ok("snapshot", json!({})).await;
    // The part of its address that held the secret was not written down.
    assert!(page.contains("Welcome, ."), "{page}");
    let evaluate = json!({"expression": "document.location.href"});
    a.refused("evaluate", evaluate.clone()).await;

    let fork = json!({"profile": "shop", "fork": true, "new": true});
    let said = a.ok("open", fork).await;
    let fork = said.split(' ').next().unwrap();
    let script = json!({"session": fork, "expression": "document.location.href"});
    let said = a.refused("evaluate", script).await;
    assert!(said.contains("a stored secret was filled"), "{said}");
    let export = json!({"session": fork, "action": "export"});
    a.refused("state", export).await;

    a.tools.host().stop().await;
    a.tools = tools(a.data.path());
    a.ok("open", json!({"profile": "shop"})).await;
    a.refused("evaluate", evaluate.clone()).await;

    a.ok(
        "profiles",
        json!({"action": "copy", "name": "shop", "to": "copy"}),
    )
    .await;
    a.ok("close", json!({})).await;
    for profile in ["shop", "copy"] {
        a.ok("open", json!({"profile": profile})).await;
        a.go("/account").await;
        a.ok("evaluate", evaluate.clone()).await;
        let said = a.ok("state", json!({"action": "export"})).await;
        let sessions = a.data.path().join("sessions");
        assert!(said.contains(sessions.to_str().unwrap()), "{said}");
    }
    a.assert_untold();
    a.tools.host().stop().await;
}

/// The rest of the login is kept, with the user's name: a session without a profile comes back signed in.
#[tokio::test(flavor = "multi_thread")]
async fn what_a_site_keeps_of_a_secret_is_not_written_down() {
    let Some(mut a) = Agent::start().await else {
        return;
    };
    a.go("/login").await;
    a.fill("textbox \"Username\"", "shop-user").await;
    a.fill("textbox \"Password\"", "shop").await;
    let button = a.at("button \"Sign in\"").await;
    a.ok("click", json!({"ref": button})).await;
    let page = a.ok("snapshot", json!({})).await;
    assert!(page.contains("Signed in as ••••"), "{page}");
    // As a site's own script would write it.
    let origin = a.site.url();
    let who = json!({"user": USER, "pass": PASSWORD}).to_string();
    let items = json!([{"name": "who", "value": who}, {"name": "theme", "value": "dark"}]);
    let state = json!({
        "cookies": [
            {"name": "sid", "value": "s-1", "domain": "127.0.0.1"},
            {"name": "last", "value": STANDARD.encode(PASSWORD), "domain": "127.0.0.1"},
        ],
        "origins": [{"origin": origin, "localStorage": items}],
    });
    let import = json!({"action": "import", "state": state});
    a.ok("state", import.clone()).await;
    a.go("/account").await;
    tokio::time::sleep(Duration::from_millis(2500)).await;
    let written = |a: &Agent| {
        let store = a.tools.host().store();
        store.flush();
        let sessions = store.open_sessions().unwrap();
        let kept: Vec<_> = sessions
            .iter()
            .map(|s| store.kept(&s.id).unwrap())
            .collect();
        format!("{kept:?}")
    };
    let told = |kept: &str| kept.contains("Zq8") || kept.contains(&STANDARD.encode(PASSWORD));
    let kept = written(&a);
    assert!(!told(&kept), "{kept}");
    assert!(
        ["s-1", "dark", USER].iter().all(|k| kept.contains(k)),
        "{kept}"
    );

    let said = a.ok("open", json!({"profile": "shop", "new": true})).await;
    let on_profile = said.split(' ').next().unwrap().to_string();
    for path in ["/login", "/account"] {
        let url = format!("{}{path}", a.site.url());
        a.ok("navigate", json!({"session": on_profile, "url": url}))
            .await;
        if path == "/login" {
            let page = a.ok("snapshot", json!({"session": on_profile})).await;
            let mut lines = page.lines();
            let line = lines.find(|l| l.contains("textbox \"Password\"")).unwrap();
            let r = line.split_once("[ref=").unwrap().1;
            let r = r.split_once(']').unwrap().0;
            let fill = json!({"session": on_profile, "ref": r, "secret": "shop"});
            a.ok("fill_secret", fill).await;
            let mut import = import.clone();
            import["session"] = on_profile.clone().into();
            a.ok("state", import).await;
        }
    }
    // A copy of it lives by what is written down.
    for asleep in [false, true] {
        if asleep {
            let close = json!({"session": on_profile, "keep": true});
            a.ok("close", close).await;
        }
        let fork = json!({"profile": "shop", "fork": true, "new": true});
        a.ok("open", fork).await;
        let kept = written(&a);
        assert!(!told(&kept), "asleep {asleep}: {kept}");
    }
    a.tools.host().stop().await;
}

/// What a page may open of the project's files.
#[tokio::test(flavor = "multi_thread")]
async fn a_file_address_opens_what_a_project_shows() {
    let Some(mut a) = Agent::start().await else {
        return;
    };
    let root = a.project.path().to_path_buf();
    for (file, text) in [
        (".vitepress/dist/index.html", "<title>Docs</title>"),
        (".env", "KEY=1"),
        (".git/config", "x"),
    ] {
        std::fs::create_dir_all(root.join(file).parent().unwrap()).unwrap();
        std::fs::write(root.join(file), text).unwrap();
    }
    let url = |path: &Path| {
        let path = path.display().to_string().replace('\\', "/");
        json!({"url": format!("file:///{}", path.trim_start_matches('/'))})
    };
    let said = a
        .ok("navigate", url(&root.join(".vitepress/dist/index.html")))
        .await;
    assert!(said.contains("Docs"), "{said}");
    a.ok("navigate", url(&root)).await;
    for closed in [
        root.join(".env"),
        root.join(".git/config"),
        a.data.path().join("browsers.db"),
        std::env::temp_dir(),
    ] {
        a.refused("navigate", url(&closed)).await;
    }
    tokio::time::sleep(Duration::from_millis(100)).await;
    a.tools.host().stop().await;
}
