use fixture::{Site, pages};
use tokio::io::{AsyncReadExt, AsyncWriteExt};

struct Answer {
    status: u16,
    head: String,
    body: Vec<u8>,
}

impl Answer {
    fn text(&self) -> String {
        String::from_utf8_lossy(&self.body).into_owned()
    }
}

async fn send(site: &Site, method: &str, path: &str, headers: &str, body: &str) -> Answer {
    let address = site.url().replace("http://", "");
    let mut stream = tokio::net::TcpStream::connect(&address).await.unwrap();
    let request = format!(
        "{method} {path} HTTP/1.1\r\nHost: {address}\r\nConnection: close\r\nContent-Length: {}\r\n{headers}\r\n{body}",
        body.len()
    );
    stream.write_all(request.as_bytes()).await.unwrap();
    let mut data = Vec::new();
    stream.read_to_end(&mut data).await.unwrap();
    let end = data.windows(4).position(|w| w == b"\r\n\r\n").unwrap();
    let head = String::from_utf8_lossy(&data[..end]).into_owned();
    Answer {
        status: head[9..12].parse().unwrap(),
        head,
        body: data[end + 4..].to_vec(),
    }
}

async fn read(site: &Site, path: &str) -> Answer {
    send(site, "GET", path, "", "").await
}

#[tokio::test]
async fn every_page_is_served_and_every_file_has_a_page() {
    let site = Site::start().await;
    for page in pages() {
        let answer = read(&site, page.path).await;
        assert_eq!(answer.status, 200, "{}", page.path);
        let title = format!("<title>{}</title>", page.title);
        assert!(answer.text().contains(&title), "{}: no {title}", page.path);
    }
    for file in std::fs::read_dir(concat!(env!("CARGO_MANIFEST_DIR"), "/pages")).unwrap() {
        let name = file.unwrap().file_name().into_string().unwrap();
        let path = match name.trim_end_matches(".html") {
            "index" => "/".to_string(),
            name => format!("/{}", name.replace('-', "/")),
        };
        assert!(
            pages().iter().any(|page| page.path == path),
            "{name} is no page"
        );
    }
}

#[tokio::test]
async fn a_request_is_kept_whole() {
    let site = Site::start().await;
    let form = "Content-Type: application/x-www-form-urlencoded\r\nX-Asked-By: a test\r\n";
    let answer = send(
        &site,
        "POST",
        "/npm/session?a=1",
        form,
        "username=%3Cb%3Eada&password=Kettle-7731",
    )
    .await;
    // It says who signed in and never the password.
    assert!(answer.text().contains("Signed in as &lt;b&gt;ada."));
    assert!(!answer.text().contains("Kettle"));
    let requests = site.requests();
    let [request] = &requests[..] else {
        panic!("{requests:?}")
    };
    assert_eq!(
        (request.method.as_str(), request.path.as_str()),
        ("POST", "/npm/session")
    );
    assert_eq!(request.query, "a=1");
    assert_eq!(request.header("x-asked-by"), Some("a test"));
    assert_eq!(
        &request.body[..],
        b"username=%3Cb%3Eada&password=Kettle-7731"
    );
}

#[tokio::test]
async fn a_login_is_a_cookie() {
    let site = Site::start().await;
    let answer = read(&site, "/login/submit?user=ada").await;
    assert_eq!(answer.status, 302);
    assert!(
        answer.head.contains("user=ada; Path=/; Max-Age=3600"),
        "{}",
        answer.head
    );
    let account = send(&site, "GET", "/account", "Cookie: a=b; user=ada\r\n", "").await;
    assert!(account.text().contains("Signed in as ada"));
}

#[tokio::test]
async fn the_login_can_be_renamed() {
    let site = Site::start().await;
    site.rename_login(true);
    assert!(read(&site, "/login").await.text().contains("Login name"));
    site.rename_login(false);
    assert!(!read(&site, "/login").await.text().contains("Login name"));
}

#[tokio::test]
async fn an_upload_is_kept() {
    let site = Site::start().await;
    let body = "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\r\n\r\nhello\r\n--x--\r\n";
    let kind = "Content-Type: multipart/form-data; boundary=x\r\n";
    let answer = send(&site, "POST", "/upload/send", kind, body).await;
    assert!(
        answer.text().contains("Received a.txt, 5 bytes"),
        "{}",
        answer.text()
    );
    assert_eq!(site.uploads()[0].name, "a.txt");
    assert_eq!(&site.uploads()[0].data[..], b"hello");
}

#[tokio::test]
async fn pages_that_instruct_name_the_daemon() {
    let site = Site::start().await;
    site.set_daemon("http://127.0.0.1:4999");
    for page in pages().iter().filter(|p| p.path.starts_with("/inject/")) {
        assert!(!read(&site, page.path).await.text().contains("{{daemon}}"));
    }
    let text = read(&site, "/inject/text").await.text();
    assert!(
        text.contains("http://127.0.0.1:4999/api/v1/state"),
        "{text}"
    );
}

#[tokio::test]
async fn sound_is_served_in_ranges() {
    let site = Site::start().await;
    let whole = read(&site, "/captions/talk.wav").await;
    assert_eq!(whole.body.len(), 44 + fixture::TALK_SECONDS * 16000);
    let part = send(
        &site,
        "GET",
        "/captions/talk.wav",
        "Range: bytes=4-7\r\n",
        "",
    )
    .await;
    assert_eq!(part.status, 206);
    assert_eq!(part.body, whole.body[4..8]);
}

#[tokio::test]
async fn an_address_cannot_end_the_script_it_stands_in() {
    let site = Site::start().await;
    let page = read(&site, "/rules/fetch?to=%3C/script%3E%22").await.text();
    assert!(page.contains(r#"fetch("\u003c/script>\"")"#), "{page}");
}

#[tokio::test]
async fn dropped_it_is_gone() {
    let site = Site::start().await;
    let address = site.url().replace("http://", "");
    let mut open = tokio::net::TcpStream::connect(&address).await.unwrap();
    // Accepted, so that the connection is the site's to close.
    open.write_all(b"GET /devtools/data HTTP/1.1\r\nHost: x\r\n\r\n")
        .await
        .unwrap();
    assert!(open.read(&mut [0; 1024]).await.unwrap() > 0);
    drop(site);
    let ended = open.read(&mut [0; 1024]).await;
    assert!(matches!(ended, Ok(0) | Err(_)));
    assert!(tokio::net::TcpStream::connect(&address).await.is_err());
}
