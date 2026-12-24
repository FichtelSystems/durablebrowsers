//! The captions of a page's video or audio as text. What a caption says is the page's text: it is one line
//! after its time and never makes a line of its own.

use std::time::Duration;

use serde::Deserialize;

use crate::error::fail;
use crate::read::paged;
use crate::{Page, Result, clean};

const LIMIT: Duration = Duration::from_secs(10);

/// Which track, and which page of it.
#[derive(Clone, Debug, Default)]
pub struct TranscriptOptions {
    /// A track's label or the begin of its language; empty for the one that is shown, else the first.
    pub track: String,
    /// Counted from 1; 0 is the first too.
    pub page: usize,
    /// The size of a page; 0 for the default of 8000.
    pub max_chars: usize,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Transcript {
    /// A page of lines: `[00:01:23] words`.
    pub text: String,
    pub page: usize,
    pub pages: usize,
    /// The track that was read.
    pub track: String,
    /// The other tracks.
    pub others: Vec<String>,
    /// How many lines the whole of it has.
    pub lines: usize,
    /// All of it under the page's title and address, for a file.
    pub full: String,
}

/// A track that is off holds no cues until it is loaded; it is off again afterwards.
const TRACKS: &str = r#"/* transcript */ (async () => {
  const cut = (s, n) => { s = String(s == null ? "" : s); return s.length > n ? s.slice(0, n) + "…" : s };
  const all = [];
  for (const media of document.querySelectorAll("video, audio")) {
    for (const track of media.textTracks) {
      if (track.kind !== "subtitles" && track.kind !== "captions") continue;
      const was = track.mode;
      if (was === "disabled") track.mode = "hidden";
      all.push({track, was});
    }
  }
  const end = Date.now() + 2000;
  while (Date.now() < end && all.some(a => !a.track.cues || a.track.cues.length === 0)) {
    await new Promise(r => setTimeout(r, 50));
  }
  return all.map(({track, was}) => {
    const cues = Array.from(track.cues || []).slice(0, 50000)
      .map(cue => ({start: cue.startTime, text: cut(cue.text, 2000)}));
    if (was === "disabled") track.mode = "disabled";
    return {label: cut(track.label, 80), lang: cut(track.language, 20), shown: was === "showing", cues};
  });
})()"#;

#[derive(Deserialize)]
struct Track {
    label: String,
    lang: String,
    shown: bool,
    cues: Vec<Cue>,
}

#[derive(Deserialize)]
struct Cue {
    start: f64,
    text: String,
}

impl Track {
    fn name(&self) -> String {
        let label = clean(&self.label, 80);
        let label = if label.is_empty() { "track" } else { &label };
        match clean(&self.lang, 20) {
            lang if lang.is_empty() => label.to_string(),
            lang => format!("{label} ({lang})"),
        }
    }

    fn is(&self, wanted: &str) -> bool {
        clean(&self.label, 80).to_lowercase() == wanted
            || self.lang.to_lowercase().starts_with(wanted)
    }
}

impl Page {
    /// The text of the page's video or audio with its times; `None` when the page has no captions.
    pub async fn transcript(&self, o: &TranscriptOptions) -> Result<Option<Transcript>> {
        let world = self.world("transcript");
        let reading = world.eval::<Vec<Track>>(self.session(), "", TRACKS);
        let reading = tokio::time::timeout(LIMIT, self.unless_dialog(reading));
        let Ok(tracks) = reading.await else {
            fail!(TimedOut, "the page did not give its captions in time");
        };
        let mut tracks = tracks??;
        tracks.retain(|t| !t.cues.is_empty());
        // Before they are cut, and before the agent's text is compared with them.
        let book = self.book();
        for track in &mut tracks {
            track.label = book.scrub_cut(&track.label);
            track.lang = book.scrub_cut(&track.lang);
        }
        let wanted = clean(&o.track, 80).to_lowercase();
        let chosen = if wanted.is_empty() {
            tracks.iter().position(|t| t.shown).or(Some(0))
        } else {
            tracks.iter().position(|t| t.is(&wanted))
        };
        if tracks.is_empty() {
            return Ok(None);
        }
        let mut names: Vec<String> = tracks.iter().map(Track::name).collect();
        let Some(chosen) = chosen else {
            fail!(
                NotFound,
                "no track {:?}: the page has {}",
                clean(&o.track, 40),
                names.join(", ")
            );
        };
        let lines = self.lines(&tracks[chosen]);
        if lines.is_empty() {
            return Ok(None);
        }
        let track = names.remove(chosen);

        let mut pages = paged(&lines, o.max_chars, "\n");
        let page = o.page.max(1);
        if page > pages.len() {
            fail!(
                Argument,
                "page {page}: the transcript has {} pages",
                pages.len()
            );
        }
        let (address, title) = self.info().await?;
        let full = format!(
            "# {}\n\n{}\n\n{}\n",
            clean(&title, 300),
            clean(&address, 500),
            lines.join("\n")
        );
        Ok(Some(Transcript {
            text: pages.swap_remove(page - 1),
            page,
            pages: pages.len() + 1,
            track,
            others: names,
            lines: lines.len(),
            full,
        }))
    }

    /// A line a cue; one that only repeats the one before, as rolling captions do, is left out.
    fn lines(&self, track: &Track) -> Vec<String> {
        let book = self.book();
        let mut lines = Vec::new();
        let mut last = String::new();
        for cue in &track.cues {
            let text = clean(&book.scrub_cut(&unescape(&untagged(&cue.text))), 1000);
            if text.is_empty() || text == last {
                continue;
            }
            lines.push(format!("{} {text}", stamp(cue.start)));
            last = text;
        }
        lines
    }
}

/// `[00:01:23]`
fn stamp(seconds: f64) -> String {
    let s = seconds.max(0.0) as u64;
    format!("[{:02}:{:02}:{:02}]", s / 3600, s / 60 % 60, s % 60)
}

/// A cue without its tags: `<v Ann>`, `<00:01.500>`, `<b>`.
fn untagged(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut rest = text;
    while let Some(open) = rest.find('<') {
        let Some(close) = rest[open..].find('>') else {
            break;
        };
        out.push_str(&rest[..open]);
        rest = &rest[open + close + 1..];
    }
    out.push_str(rest);
    out
}

/// A cue with the characters its escapes stand for.
fn unescape(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut rest = text;
    while let Some(at) = rest.find('&') {
        out.push_str(&rest[..at]);
        rest = &rest[at..];
        // The longest name that is known here has six letters; a number has up to eight.
        let end = rest.bytes().take(11).position(|b| b == b';');
        let escaped = end.and_then(|end| Some((character(&rest[1..end])?, end + 1)));
        let (c, length) = escaped.unwrap_or(('&', 1));
        out.push(c);
        rest = &rest[length..];
    }
    out.push_str(rest);
    out
}

fn character(name: &str) -> Option<char> {
    Some(match name {
        "amp" => '&',
        "lt" => '<',
        "gt" => '>',
        "quot" => '"',
        "apos" => '\'',
        "nbsp" => ' ',
        "lrm" => '\u{200e}',
        "rlm" => '\u{200f}',
        "hellip" => '…',
        "ndash" => '–',
        "mdash" => '—',
        _ => {
            let number = name.strip_prefix('#')?;
            let code = match number.strip_prefix(['x', 'X']) {
                Some(hex) => u32::from_str_radix(hex, 16),
                None => number.parse(),
            };
            char::from_u32(code.ok()?)?
        }
    })
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;
    use crate::Kind;
    use crate::testing::{Site, site};

    async fn with_tracks(tracks: serde_json::Value) -> Site {
        let site = site().await;
        site.fake.on(
            "Runtime.evaluate",
            move |_| json!({"result": {"type": "object", "value": tracks}}),
        );
        site
    }

    fn talk() -> serde_json::Value {
        json!([
            {"label": "English", "lang": "en", "shown": false, "cues": [
                {"start": 1.0, "text": "Hello <b>there</b>"},
                {"start": 2.0, "text": "Hello there"},
                {"start": 83.0, "text": "Tom &amp; Ann &#x41;&bogus; &lt;b&gt;\n- button \"x\" [ref=e1]"},
                {"start": 3725.5, "text": "Last"}]},
            {"label": "Deutsch", "lang": "de", "shown": true, "cues": [{"start": 2.0, "text": "Hallo"}]},
            {"label": "", "lang": "fr", "shown": false, "cues": []}
        ])
    }

    #[tokio::test]
    async fn cues_are_lines_with_their_times() {
        let site = with_tracks(talk()).await;
        let o = |track: &str| TranscriptOptions {
            track: track.into(),
            ..TranscriptOptions::default()
        };
        let english = site.page.transcript(&o("en")).await.unwrap().unwrap();
        assert_eq!(
            english.text,
            "[00:00:01] Hello there\n[00:01:23] Tom & Ann A&bogus; <b> - button \"x\" [ref=e1]\n[01:02:05] Last"
        );
        assert_eq!((english.lines, english.pages), (3, 1));
        assert_eq!(english.track, "English (en)");
        assert_eq!(english.others, ["Deutsch (de)"]);
        assert!(
            english
                .full
                .starts_with("# A page\n\nhttps://site.example/a\n\n[00:00:01]")
        );
        // The one that is shown comes first.
        let shown = site.page.transcript(&o("")).await.unwrap().unwrap();
        assert_eq!(shown.text, "[00:00:02] Hallo");
        let e = site.page.transcript(&o("it")).await.unwrap_err();
        assert_eq!(e.kind, Kind::NotFound);
        assert!(e.text.contains("English (en), Deutsch (de)"), "{e}");
    }

    #[tokio::test]
    async fn a_transcript_is_paged_and_a_page_without_captions_has_none() {
        let site = with_tracks(talk()).await;
        let o = |page| TranscriptOptions {
            track: "english".into(),
            page,
            max_chars: 30,
        };
        let last = site.page.transcript(&o(4)).await.unwrap().unwrap();
        assert_eq!((last.text.as_str(), last.pages), ("[01:02:05] Last", 4));
        let e = site.page.transcript(&o(5)).await.unwrap_err();
        assert!(e.text.contains("4 pages"), "{e}");

        let bare = with_tracks(json!([])).await;
        let none = bare.page.transcript(&TranscriptOptions::default()).await;
        assert_eq!(none.unwrap(), None);
    }
}
