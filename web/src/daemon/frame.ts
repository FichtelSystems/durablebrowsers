/** One picture of a browser as it comes over the socket. */
export interface Frame {
  id: string;
  /** The page's size in CSS pixels when it was taken. */
  width: number;
  height: number;
  jpeg: Uint8Array<ArrayBuffer>;
}

const PICTURE = 1;
const text = new TextDecoder();

export function readFrame(message: ArrayBuffer): Frame | null {
  const bytes = new Uint8Array(message);
  const length = bytes[1] ?? 0;
  const head = 2 + length + 4;
  if (bytes[0] !== PICTURE || length === 0 || bytes.length <= head) return null;
  const sizes = new DataView(message, 2 + length, 4);
  return { id: text.decode(bytes.subarray(2, 2 + length)), width: sizes.getUint16(0), height: sizes.getUint16(2), jpeg: bytes.subarray(head) };
}

export function writeFrame(id: string, width: number, height: number, jpeg: Uint8Array): ArrayBuffer {
  const name = new TextEncoder().encode(id);
  const bytes = new Uint8Array(2 + name.length + 4 + jpeg.length);
  bytes[0] = PICTURE;
  bytes[1] = name.length;
  bytes.set(name, 2);
  const sizes = new DataView(bytes.buffer, 2 + name.length, 4);
  sizes.setUint16(0, width);
  sizes.setUint16(2, height);
  bytes.set(jpeg, 2 + name.length + 4);
  return bytes.buffer;
}
