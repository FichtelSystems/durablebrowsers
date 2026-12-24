//! Pictures as answers, and as files when an agent wants to keep one.

use page::{Error, Kind, Look, Shot};

use crate::Result;
use crate::base::size;
use crate::call::{On, Said};
use crate::files;
use crate::tabs::shown;

pub(crate) fn said(shot: Shot) -> Said {
    let mut said = Said::note(match shot.what.as_str() {
        "view" | "clip" => String::new(),
        "page" => "the whole page".to_string(),
        what => what.to_string(),
    });
    for note in shot.notes {
        said.body += &format!("({note})\n");
    }
    said.pictures.push(shot.jpeg);
    said
}

/// The page as each of these devices shows it, in one picture.
pub(crate) async fn devices(on: &On<'_>, names: &[String], full_page: bool) -> Result<Said> {
    let mut looks = Vec::new();
    for name in names {
        if let Some(size) = size(Some(name), None)? {
            looks.push(Look {
                label: format!("{} {}x{}", size.name, size.view.width, size.view.height),
                view: size.view,
            });
        }
    }
    let list: String = looks.iter().map(|l| format!("- {}\n", l.label)).collect();
    let mut said = said(on.page.looks(&looks, full_page).await?);
    said.body.insert_str(0, &list);
    Ok(said)
}

/// Writes the answer's picture into a file of the agent's too.
pub(crate) async fn keep(on: &On<'_>, said: &mut Said, to: Option<&str>) -> Result<()> {
    let (Some(to), Some(jpeg)) = (to, said.pictures.first()) else {
        return Ok(());
    };
    let file = files::writable(on, to, &["jpg", "jpeg"])?;
    write(&file, jpeg.clone()).await?;
    said.body += &format!("saved to {}\n", shown(&file));
    Ok(())
}

pub(crate) async fn write(file: &std::path::Path, bytes: Vec<u8>) -> Result<()> {
    written(file, tokio::fs::write(file, bytes).await)
}

/// [`write`] for what no other user of the computer may read. On Windows the folders of a person are closed
/// to others already.
pub(crate) async fn write_private(file: &std::path::Path, bytes: Vec<u8>) -> Result<()> {
    let mut options = tokio::fs::OpenOptions::new();
    options.write(true).create(true).truncate(true);
    #[cfg(unix)]
    options.mode(0o600);
    let write = async {
        use tokio::io::AsyncWriteExt;
        let mut to = options.open(file).await?;
        // One that was there keeps its rights otherwise.
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            to.set_permissions(std::fs::Permissions::from_mode(0o600))
                .await?;
        }
        to.write_all(&bytes).await?;
        to.flush().await
    };
    written(file, write.await)
}

fn written(file: &std::path::Path, done: std::io::Result<()>) -> Result<()> {
    done.map_err(|e| {
        Error::new(
            Kind::Refused,
            format!("{} cannot be written: {e}.", shown(file)),
        )
    })
}
