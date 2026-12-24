//! Pictures as pixels: reading and writing JPEG, making them smaller. Slow enough to belong on a thread that
//! may wait: call it through [`aside`].

use std::io::Cursor;

use image::codecs::jpeg::{JpegDecoder, JpegEncoder};
use image::imageops::{FilterType, resize};
use image::{DynamicImage, ImageDecoder, RgbImage};

use crate::{Error, Kind, Result};

fn unreadable(e: impl std::fmt::Display) -> Error {
    Error::new(
        Kind::Browser,
        format!("the browser's picture cannot be read ({e}): take it again"),
    )
}

/// Width and height, from the head of the file.
pub(crate) fn size(jpeg: &[u8]) -> Result<(u32, u32)> {
    Ok(JpegDecoder::new(Cursor::new(jpeg))
        .map_err(unreadable)?
        .dimensions())
}

pub(crate) fn decode(jpeg: &[u8]) -> Result<RgbImage> {
    let decoder = JpegDecoder::new(Cursor::new(jpeg)).map_err(unreadable)?;
    Ok(DynamicImage::from_decoder(decoder)
        .map_err(unreadable)?
        .into_rgb8())
}

pub(crate) fn encode(picture: &RgbImage, quality: u8) -> Result<Vec<u8>> {
    let mut out = Vec::new();
    JpegEncoder::new_with_quality(&mut out, quality)
        .encode_image(picture)
        .map_err(unreadable)?;
    Ok(out)
}

/// The picture at another size; the same one when it has it already.
pub(crate) fn fit(picture: RgbImage, width: u32, height: u32) -> RgbImage {
    if picture.dimensions() == (width, height) {
        return picture;
    }
    resize(&picture, width, height, FilterType::CatmullRom)
}

/// Runs work on pixels beside the async tasks.
pub(crate) async fn aside<T: Send + 'static>(
    work: impl FnOnce() -> Result<T> + Send + 'static,
) -> Result<T> {
    match tokio::task::spawn_blocking(work).await {
        Ok(done) => done,
        Err(e) => Err(unreadable(e)),
    }
}
