#define _POSIX_C_SOURCE 200809L
#include "video_ring.h"
#include "log.h"

#include <errno.h>
#include <pthread.h>
#include <stdatomic.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/uio.h>
#include <unistd.h>

typedef struct
{
    uint32_t magic;
    uint32_t version;
    uint32_t small_count;
    uint32_t small_stride;
    uint32_t large_count;
    uint32_t large_stride;
    uint32_t headroom;
    uint32_t reserved[9];
    _Atomic uint32_t refcnt[JETKVM_RING_TOTAL_SLOTS];
} video_ring_header_t;

static int ring_sock_fd = -1;
static uint8_t *ring_base = NULL;
static video_ring_header_t *ring_hdr = NULL;
static pthread_mutex_t ring_sock_mutex = PTHREAD_MUTEX_INITIALIZER;
// The H.264 thread and the JPEG thread both take slots, so the cursors are atomic.
// A cursor is only a hint for where the search starts.
static _Atomic uint32_t small_cursor = 0;
static _Atomic uint32_t large_cursor = 0;

static inline void put_le16(uint8_t *dst, uint16_t v)
{
    dst[0] = (uint8_t)(v & 0xffu);
    dst[1] = (uint8_t)((v >> 8) & 0xffu);
}

static inline void put_le32(uint8_t *dst, uint32_t v)
{
    dst[0] = (uint8_t)(v & 0xffu);
    dst[1] = (uint8_t)((v >> 8) & 0xffu);
    dst[2] = (uint8_t)((v >> 16) & 0xffu);
    dst[3] = (uint8_t)((v >> 24) & 0xffu);
}

static inline void put_le64(uint8_t *dst, uint64_t v)
{
    put_le32(dst, (uint32_t)(v & 0xffffffffu));
    put_le32(dst + 4, (uint32_t)(v >> 32));
}

static inline uint8_t *ring_slot_ptr(uint32_t slot)
{
    if (slot < JETKVM_RING_SMALL_COUNT)
    {
        return ring_base + JETKVM_RING_HEADER_BYTES + (size_t)slot * JETKVM_RING_SMALL_STRIDE;
    }
    uint32_t large_idx = slot - JETKVM_RING_SMALL_COUNT;
    return ring_base + JETKVM_RING_HEADER_BYTES +
           (size_t)JETKVM_RING_SMALL_COUNT * JETKVM_RING_SMALL_STRIDE +
           (size_t)large_idx * JETKVM_RING_LARGE_STRIDE;
}

// A failed write leaves the app without video and can stop in the middle of a
// frame. The process exits, so that the app starts it again with a new socket.
static void ring_socket_failed(void)
{
    log_error("video ring: failed to write to the video socket: %s", strerror(errno));
    _exit(1);
}

static int write_all_fd(int fd, const uint8_t *buf, size_t len)
{
    size_t written = 0;
    while (written < len)
    {
        ssize_t n = write(fd, buf + written, len - written);
        if (n < 0)
        {
            if (errno == EINTR)
                continue;
            return -1;
        }
        if (n == 0)
        {
            errno = EIO;
            return -1;
        }
        written += (size_t)n;
    }
    return 0;
}

static int writev_all_fd(int fd, struct iovec *iov, int iovcnt)
{
    int idx = 0;
    while (idx < iovcnt)
    {
        ssize_t n = writev(fd, iov + idx, iovcnt - idx);
        if (n < 0)
        {
            if (errno == EINTR)
                continue;
            return -1;
        }
        if (n == 0)
        {
            errno = EIO;
            return -1;
        }
        size_t rem = (size_t)n;
        while (idx < iovcnt && rem >= iov[idx].iov_len)
        {
            rem -= iov[idx].iov_len;
            idx++;
        }
        if (idx < iovcnt && rem > 0)
        {
            iov[idx].iov_base = (uint8_t *)iov[idx].iov_base + rem;
            iov[idx].iov_len -= rem;
        }
    }
    return 0;
}

static int ring_acquire_slot(size_t payload_len, bool prefer_large, uint32_t *out_slot)
{
    if (ring_hdr == NULL)
        return -1;

    if (!prefer_large && payload_len <= JETKVM_RING_SMALL_STRIDE - JETKVM_RING_HEADROOM)
    {
        uint32_t start = atomic_load_explicit(&small_cursor, memory_order_relaxed);
        for (uint32_t i = 0; i < JETKVM_RING_SMALL_COUNT; i++)
        {
            uint32_t slot = (start + i) % JETKVM_RING_SMALL_COUNT;
            uint32_t expected = 0;
            if (atomic_compare_exchange_strong_explicit(
                    &ring_hdr->refcnt[slot], &expected, 1u,
                    memory_order_acquire, memory_order_relaxed))
            {
                atomic_store_explicit(&small_cursor, (slot + 1u) % JETKVM_RING_SMALL_COUNT, memory_order_relaxed);
                *out_slot = slot;
                return 0;
            }
        }
    }

    if (payload_len <= JETKVM_RING_LARGE_STRIDE - JETKVM_RING_HEADROOM)
    {
        uint32_t start = atomic_load_explicit(&large_cursor, memory_order_relaxed);
        for (uint32_t i = 0; i < JETKVM_RING_LARGE_COUNT; i++)
        {
            uint32_t idx = (start + i) % JETKVM_RING_LARGE_COUNT;
            uint32_t slot = JETKVM_RING_SMALL_COUNT + idx;
            uint32_t expected = 0;
            if (atomic_compare_exchange_strong_explicit(
                    &ring_hdr->refcnt[slot], &expected, 1u,
                    memory_order_acquire, memory_order_relaxed))
            {
                atomic_store_explicit(&large_cursor, (idx + 1u) % JETKVM_RING_LARGE_COUNT, memory_order_relaxed);
                *out_slot = slot;
                return 0;
            }
        }
    }

    return -1;
}

// video_ring_init must run before the video starts. The sender threads read the
// socket and the ring without a lock.
int video_ring_init(int sock_fd, int ring_fd)
{
    if (sock_fd < 0)
        return -1;

    int dup_sock = dup(sock_fd);
    if (dup_sock < 0)
    {
        log_error("video_ring_init: dup(sock_fd) failed: %s", strerror(errno));
        return -1;
    }

    int sndbuf = 256 * 1024;
    setsockopt(dup_sock, SOL_SOCKET, SO_SNDBUF, &sndbuf, sizeof(sndbuf));

    uint8_t *mapped = NULL;
    if (ring_fd >= 0)
    {
        void *ptr = mmap(NULL, JETKVM_RING_TOTAL_BYTES, PROT_READ | PROT_WRITE, MAP_SHARED, ring_fd, 0);
        if (ptr == MAP_FAILED)
        {
            log_warn("video_ring_init: mmap failed (%s), using direct socket writev", strerror(errno));
        }
        else
        {
            video_ring_header_t *hdr = (video_ring_header_t *)ptr;
            if (hdr->magic == JETKVM_RING_MAGIC && hdr->version == JETKVM_RING_VERSION &&
                hdr->small_count == JETKVM_RING_SMALL_COUNT &&
                hdr->large_count == JETKVM_RING_LARGE_COUNT &&
                hdr->headroom == JETKVM_RING_HEADROOM)
            {
                mapped = (uint8_t *)ptr;
                log_info("video_ring_init: shared-memory ring enabled (%u bytes)", JETKVM_RING_TOTAL_BYTES);
            }
            else
            {
                log_warn("video_ring_init: ring header mismatch, falling back to socket writev");
                munmap(ptr, JETKVM_RING_TOTAL_BYTES);
            }
        }
    }

    pthread_mutex_lock(&ring_sock_mutex);
    if (ring_sock_fd >= 0)
        close(ring_sock_fd);
    ring_sock_fd = dup_sock;
    if (ring_base != NULL)
        munmap(ring_base, JETKVM_RING_TOTAL_BYTES);
    ring_base = mapped;
    ring_hdr = (video_ring_header_t *)mapped;
    pthread_mutex_unlock(&ring_sock_mutex);
    return 0;
}

bool video_ring_active(void)
{
    return ring_sock_fd >= 0;
}

static int video_ring_send_common(uint8_t kind, const uint8_t *data, size_t len, uint64_t pts_us,
                                  uint16_t width, uint16_t height, bool prefer_large)
{
    if (ring_sock_fd < 0 || data == NULL || len == 0)
        return -1;

    uint32_t slot = 0;
    if (ring_acquire_slot(len, prefer_large, &slot) == 0)
    {
        uint8_t *dst = ring_slot_ptr(slot) + JETKVM_RING_HEADROOM;
        memcpy(dst, data, len);
        atomic_thread_fence(memory_order_release);

        uint8_t desc[21];
        put_le32(desc, (uint32_t)len);
        put_le64(desc + 4, pts_us);
        desc[12] = kind | JETKVM_FRAME_KIND_SHM;
        put_le32(desc + 13, slot);
        put_le16(desc + 17, width);
        put_le16(desc + 19, height);

        pthread_mutex_lock(&ring_sock_mutex);
        int rc = write_all_fd(ring_sock_fd, desc, sizeof(desc));
        pthread_mutex_unlock(&ring_sock_mutex);
        if (rc != 0)
            ring_socket_failed();
        return rc;
    }

    // No free slot, or the frame is larger than a slot: send the bytes over the socket.
    uint8_t hdr[13];
    put_le32(hdr, (uint32_t)len);
    put_le64(hdr + 4, pts_us);
    hdr[12] = kind;

    struct iovec iov[2];
    iov[0].iov_base = hdr;
    iov[0].iov_len = sizeof(hdr);
    iov[1].iov_base = (void *)data;
    iov[1].iov_len = len;

    pthread_mutex_lock(&ring_sock_mutex);
    int rc = writev_all_fd(ring_sock_fd, iov, 2);
    pthread_mutex_unlock(&ring_sock_mutex);
    if (rc != 0)
        ring_socket_failed();
    return rc;
}

int video_ring_send_video(const uint8_t *data, size_t len, uint64_t pts_us, int codec, uint16_t width, uint16_t height)
{
    uint8_t kind = codec == 1 ? JETKVM_FRAME_KIND_H265 : JETKVM_FRAME_KIND_H264;
    return video_ring_send_common(kind, data, len, pts_us, width, height, false);
}

int video_ring_send_jpeg(const uint8_t *data, size_t len, uint64_t pts_us, uint16_t width, uint16_t height)
{
    return video_ring_send_common(JETKVM_FRAME_KIND_JPEG, data, len, pts_us, width, height, true);
}
