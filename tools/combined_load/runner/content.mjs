import { createHash } from 'node:crypto';

export const seededBytes = (seed, length) => {
  const bytes = new Uint8Array(length);
  let x = (Math.imul(seed + 1, 0x9e3779b1) >>> 0) || 0x9e3779b1;
  for (let i = 0; i < length; i++) {
    x ^= x << 13;
    x ^= x >>> 17;
    x ^= x << 5;
    x >>>= 0;
    bytes[i] = x & 0xff;
  }
  return bytes;
};

export const sha256 = bytes => createHash('sha256').update(bytes).digest('hex');

export const IMAGE_BLOCK_BYTES = 1024 * 1024;

export function imageBytes(seed, blocks) {
  const image = Buffer.alloc(blocks * IMAGE_BLOCK_BYTES);
  for (let n = 0; n < blocks; n++) image.set(seededBytes(seed + n, IMAGE_BLOCK_BYTES), n * IMAGE_BLOCK_BYTES);
  return image;
}

export function blockChecksums(image) {
  const sums = [];
  for (let at = 0; at + IMAGE_BLOCK_BYTES <= image.length; at += IMAGE_BLOCK_BYTES) {
    sums.push(sha256(image.subarray(at, at + IMAGE_BLOCK_BYTES)));
  }
  return sums;
}
