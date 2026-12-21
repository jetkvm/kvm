#ifndef VIDEO_DAEMON_VIDEO_RING_H
#define VIDEO_DAEMON_VIDEO_RING_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

// Shared-memory ring layout mirrored in internal/native/frame_ring.go.
#define JETKVM_RING_MAGIC        0x4A4B5652u // "JKVR"
#define JETKVM_RING_VERSION      1u
#define JETKVM_RING_HEADER_BYTES 4096u
#define JETKVM_RING_HEADROOM     32u
#define JETKVM_RING_SMALL_COUNT  32u
#define JETKVM_RING_SMALL_STRIDE (64u * 1024u)
#define JETKVM_RING_LARGE_COUNT  8u
#define JETKVM_RING_LARGE_STRIDE (512u * 1024u)
#define JETKVM_RING_TOTAL_SLOTS  (JETKVM_RING_SMALL_COUNT + JETKVM_RING_LARGE_COUNT)
#define JETKVM_RING_TOTAL_BYTES  (JETKVM_RING_HEADER_BYTES + \
    (JETKVM_RING_SMALL_COUNT * JETKVM_RING_SMALL_STRIDE) + \
    (JETKVM_RING_LARGE_COUNT * JETKVM_RING_LARGE_STRIDE))

#define JETKVM_FRAME_KIND_H264   0u
#define JETKVM_FRAME_KIND_JPEG   1u
#define JETKVM_FRAME_KIND_H265   2u
#define JETKVM_FRAME_KIND_SHM    0x80u

int video_ring_init(int sock_fd, int ring_fd);
bool video_ring_active(void);
int video_ring_send_video(const uint8_t *data, size_t len, uint64_t pts_us, int codec, uint16_t width, uint16_t height);
int video_ring_send_jpeg(const uint8_t *data, size_t len, uint64_t pts_us, uint16_t width, uint16_t height);

#endif // VIDEO_DAEMON_VIDEO_RING_H
