//! The pages the tests look at, and what helps to look at the pictures.

use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use axum::Router;
use axum::extract::{Query, State};
use axum::http::{Uri, header};
use axum::response::{Html, IntoResponse};
use axum::routing::get;
use image::RgbImage;
use page::{Page, Tabs};
use serde_json::Value;

use super::chrome::{self, Chrome};

pub(crate) struct Rig {
    pub(crate) tabs: Tabs,
    pub(crate) page: Page,
    pub(crate) url: String,
    pub(crate) hits: Hits,
    pub(crate) chrome: Chrome,
}

/// How often each path was asked for.
#[derive(Clone, Default)]
pub(crate) struct Hits(Arc<Mutex<HashMap<String, usize>>>);

impl Hits {
    pub(crate) fn of(&self, path: &str) -> usize {
        self.0.lock().unwrap().get(path).copied().unwrap_or(0)
    }
}

/// A browser with a tab and a server; `None` when no real browser is wanted.
pub(crate) async fn rig() -> Option<Rig> {
    if !chrome::wanted() {
        return None;
    }
    let hits = Hits::default();
    let app = Router::new()
        .route("/slow.svg", get(slow))
        .fallback(any)
        .with_state(hits.clone());
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    tokio::spawn(async move { axum::serve(listener, app).await });
    let chrome = Chrome::start().await;
    let tabs = Tabs::new(&chrome.conn, &chrome.target, None).await.unwrap();
    let page = tabs.selected();
    Some(Rig {
        tabs,
        page,
        url: format!("http://127.0.0.1:{port}"),
        hits,
        chrome,
    })
}

pub(crate) fn red_svg() -> &'static str {
    "<svg xmlns='http://www.w3.org/2000/svg' width='200' height='100'><rect width='200' height='100' fill='red'/></svg>"
}

async fn slow(Query(q): Query<HashMap<String, u64>>) -> impl IntoResponse {
    tokio::time::sleep(Duration::from_millis(q["ms"])).await;
    ([(header::CONTENT_TYPE, "image/svg+xml")], red_svg())
}

async fn any(State(hits): State<Hits>, uri: Uri) -> axum::response::Response {
    let path = uri.path().to_string();
    *hits.0.lock().unwrap().entry(path.clone()).or_default() += 1;
    let svg = [(header::CONTENT_TYPE, "image/svg+xml")];
    match path.as_str() {
        "/red.svg" => (svg, red_svg()).into_response(),
        "/never.woff2" => {
            tokio::time::sleep(Duration::from_secs(20)).await;
            "".into_response()
        }
        "/late.js" => {
            tokio::time::sleep(Duration::from_millis(1500)).await;
            (
                [(header::CONTENT_TYPE, "text/javascript")],
                "document.body.style.background = 'green'",
            )
                .into_response()
        }
        "/other.js" => (
            [(header::CONTENT_TYPE, "text/javascript")],
            "window.ran = 'yes'",
        )
            .into_response(),
        "/two.pdf" => ([(header::CONTENT_TYPE, "application/pdf")], pdf()).into_response(),
        _ => Html(html(&path, uri.query().unwrap_or_default())).into_response(),
    }
}

fn html(path: &str, query: &str) -> String {
    let head = "<!doctype html><meta name=viewport content='width=device-width'>";
    let body = match path {
        "/text" => text(),
        "/lazy" => {
            let images: String = (0..60)
                .map(|i| {
                    let id = if i == 59 { "id=last" } else { "" };
                    format!("<img {id} loading=lazy width=200 height=100 src='/red.svg?{i}'>")
                })
                .collect();
            format!(
                "<style>body{{margin:0}}header{{position:sticky;top:0;height:60px;background:blue}}img{{display:block}}</style><header></header><p style='height:5000px;margin:0'></p>{images}"
            )
        }
        "/tall" => "<style>body{margin:0}</style><div style='height:30000px;background:red'></div><div style='height:6000px;background:green'></div>".into(),
        "/slow" => format!(
            "<style>body{{margin:0}}img{{display:block;width:200px;height:100px}}</style><script>onload = () => setTimeout(() => {{ const i = new Image(); i.src = '/slow.svg?{query}'; document.body.append(i) }}, 0)</script><body>"
        ),
        "/font" => "<style>@font-face{font-family:f;src:url(/never.woff2)}p{font:20px f}</style><script>onload = () => setTimeout(() => document.body.innerHTML = '<p>text', 0)</script><body>".into(),
        "/busy" => "<p>busy</p><script>onload = () => setTimeout(() => { for (;;); }, 100)</script>".into(),
        // Without a viewport of its own a phone shows it 980 wide.
        "/wide" => return "<!doctype html><style>body{margin:0}div{height:200px;display:flex}i{flex:1;background:red}b{flex:1;background:green}</style><div><i></i><b></b></div>".into(),
        "/light" => "<img src=/red.svg><script>document.write(`<script src=http://localhost:${location.port}/other.js></scr` + `ipt>`)</script>".into(),
        "/motion" => "<style>@keyframes go{to{transform:translateX(500px)}}.moving{width:50px;height:50px;background:red;animation:go 1s linear infinite alternate}</style><div class=moving></div>".into(),
        "/menu" => "<style>body{margin:0;font:20px sans-serif}#m{opacity:0;transform:translateX(0);transition:opacity .3s ease-out,transform .3s ease-out;width:200px;height:200px;background:red}.open #m{opacity:1;transform:translateX(600px)}</style><button onclick='document.body.classList.toggle(`open`)'>Options</button><div id=m role=menu aria-label=Options>Menu</div>".into(),
        "/script" => "<style>body{margin:0}#b{position:absolute;top:100px;left:0;width:100px;height:100px;background:red}</style><button onclick='go()'>Start</button><div id=b></div><script>function go(){const t0=performance.now();const f=t=>{const x=Math.min((t-t0)/500,1);b.style.left=1000*x+`px`;if(x<1)requestAnimationFrame(f)};requestAnimationFrame(f)}</script>".into(),
        "/early" => "<body style='background:red'><p>skeleton</p><script src=/late.js async></script>".into(),
        "/still" => "<style>body{margin:0;background:red}</style><p id=p>still</p>".into(),
        "/busy-cast" => "<style>body{margin:0}</style><h1 id=n>0</h1><script>let i=0;const f=()=>{n.textContent=++i;document.body.style.background=i%2?`red`:`white`;requestAnimationFrame(f)};f()</script>".into(),
        "/green" => "<body style='background:green;margin:0'>".into(),
        "/video" => "<canvas id=c width=320 height=180></canvas><p id=s>Filming</p><video id=v width=320 height=180 muted></video><script>
            const x=c.getContext('2d');let t0=performance.now();
            const draw=()=>{const t=(performance.now()-t0)/1000;x.fillStyle=t<1?'red':t<2?'green':'blue';x.fillRect(0,0,320,180);if(t<3)requestAnimationFrame(draw)};draw();
            const r=new MediaRecorder(c.captureStream(30),{mimeType:'video/webm'});const parts=[];r.ondataavailable=e=>parts.push(e.data);
            r.onstop=()=>{v.src=URL.createObjectURL(new Blob(parts));v.onloadedmetadata=()=>{v.currentTime=1e6;v.onseeked=()=>{v.onseeked=null;v.currentTime=0;s.textContent='Clip ready'}}};
            r.start();setTimeout(()=>r.stop(),3000)</script>".into(),
        _ => "<p>nothing here</p>".into(),
    };
    format!("{head}{body}")
}

/// A page as a documentation site has it: a menu, headings, text, code and a table.
fn text() -> String {
    let words = "The browser keeps its logins and its tabs when the agent that opened it is gone, and the next call finds the page as it was left, with every reference still pointing at the same element of the same document.";
    let mut body = String::from(
        "<title>Docs</title><style>body{margin:0;font:16px/1.5 sans-serif;color:#111}nav{position:absolute;width:220px;padding:20px}main{margin-left:260px;max-width:860px;padding:20px}@media(max-width:700px){nav{display:none}main{margin:0}}code,pre{background:#f3f3f3;font:14px monospace}pre{padding:12px}td{border:1px solid #888;padding:4px 10px}</style><nav>",
    );
    for i in 1..20 {
        body += &format!("<p style='margin:6px 0'><a href='#{i}'>Chapter {i}</a></p>");
    }
    body += "</nav><main>";
    for i in 1..14 {
        body += &format!(
            "<h2 id={i}>{i}. How a session lives</h2><p>{words}</p><p>{words} <a href=#>Read more</a></p>\
             <pre>let page = session.open(\"https://example.com/{i}\").await?;\npage.click(\"e12\").await?;</pre>\
             <table><tr><td>idle</td><td>10 minutes</td><td>until a browser sleeps</td></tr><tr><td>max_live</td><td>20</td><td>live browsers</td></tr></table>"
        );
    }
    body
}

/// Two pages, the first half red, the second half green.
fn pdf() -> Vec<u8> {
    let mut out = String::from("%PDF-1.4\n");
    let mut places = Vec::new();
    let draw = |colour: &str| format!("{colour} rg 0 0 595 421 re f");
    let stream = |s: String| format!("<< /Length {} >>\nstream\n{s}\nendstream", s.len());
    let page = |content: usize| {
        format!(
            "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents {content} 0 R /Resources << >> >>"
        )
    };
    let objects = [
        "<< /Type /Catalog /Pages 2 0 R >>".to_string(),
        "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>".to_string(),
        page(5),
        page(6),
        stream(draw("1 0 0")),
        stream(draw("0 0.5 0")),
    ];
    for (i, object) in objects.iter().enumerate() {
        places.push(out.len());
        out += &format!("{} 0 obj\n{object}\nendobj\n", i + 1);
    }
    let table = out.len();
    out += "xref\n0 7\n0000000000 65535 f \n";
    for place in places {
        out += &format!("{place:010} 00000 n \n");
    }
    out += &format!("trailer\n<< /Size 7 /Root 1 0 R >>\nstartxref\n{table}\n%%EOF\n");
    out.into_bytes()
}

/// A picture's pixels.
pub(crate) struct Pixels(RgbImage);

impl Pixels {
    pub(crate) fn of(jpeg: &[u8]) -> Pixels {
        Pixels(image::load_from_memory(jpeg).unwrap().into_rgb8())
    }

    pub(crate) fn at(&self, x: f64, y: f64) -> [u8; 3] {
        self.0.get_pixel(x as u32, y as u32).0
    }

    pub(crate) fn count(&self, like: impl Fn(&[u8; 3]) -> bool) -> usize {
        self.0.pixels().filter(|p| like(&p.0)).count()
    }

    pub(crate) fn size(&self) -> (u32, u32) {
        self.0.dimensions()
    }

    /// How many pixels are not the same as another picture's, and by how much at most.
    pub(crate) fn differs(&self, other: &Pixels) -> (usize, u8) {
        assert_eq!(self.size(), other.size());
        let by = |(a, b): (&image::Rgb<u8>, &image::Rgb<u8>)| {
            a.0.iter().zip(b.0).map(|(a, b)| a.abs_diff(b)).max()
        };
        let pairs = self.0.pixels().zip(other.0.pixels());
        let moved: Vec<u8> = pairs.filter_map(by).filter(|by| *by > 0).collect();
        (moved.len(), moved.iter().copied().max().unwrap_or(0))
    }

    /// Where the first column with this colour is, on a row.
    pub(crate) fn first(&self, y: u32, colour: [u8; 3]) -> Option<u32> {
        (0..self.0.width()).find(|x| near(self.0.get_pixel(*x, y).0, colour))
    }
}

pub(crate) fn near(a: [u8; 3], b: [u8; 3]) -> bool {
    a.iter().zip(b).all(|(a, b)| a.abs_diff(b) < 40)
}

/// Keeps a picture for a person to look at, when `LOOK` names a folder.
pub(crate) fn keep(name: &str, jpeg: &[u8]) {
    if let Ok(dir) = std::env::var("LOOK") {
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(format!("{dir}/{name}.jpg"), jpeg).unwrap();
    }
}

/// The value of a script in the page.
pub(crate) async fn js(page: &Page, script: &str) -> Value {
    page.probe_js(script).await.unwrap()
}
