//go:build linux && arm

#define _GNU_SOURCE
#include "packetizer.h"

#include <errno.h>
#include <netinet/in.h>
#include <poll.h>
#include <stdlib.h>
#include <string.h>
#include <sys/uio.h>
#include <time.h>

#include <openssl/evp.h>
#include <openssl/hmac.h>

#ifndef UDP_SEGMENT
#define UDP_SEGMENT 103
#endif

#define RTP_HEADER_SIZE 12
#define RTP_EXTENSION_HEADER_SIZE 4
#define RTP_EXTENSION_SIZE 4
#define RTP_EXTENSION_COUNT 2
#define AUTH_TAG_SIZE 10
#define AUTH_KEY_SIZE 20
#define SALT_SIZE 14
#define MAX_HEADER_SIZE (RTP_HEADER_SIZE + RTP_EXTENSION_HEADER_SIZE + RTP_EXTENSION_COUNT * RTP_EXTENSION_SIZE)
#define MAX_PAYLOAD_SIZE 1180
#define BATCH 16
#define SEND_TIMEOUT_MS 50

_Static_assert(MAX_HEADER_SIZE + MAX_PAYLOAD_SIZE + AUTH_TAG_SIZE <= VIDEOSEND_SLOT_SIZE, "a packet fits its slot");

typedef struct
{
    uint32_t index;
    uint16_t header_len;
    uint16_t payload_len;
    uint8_t send_time_offset; // 0 without the extension
    bool sealed;
    bool used;
} packet_info_t;

struct videosend
{
    EVP_CIPHER_CTX *aes;
    HMAC_CTX *hmac;
    uint8_t salt[SALT_SIZE];
    bool segmentation;
    packet_info_t info[VIDEOSEND_HISTORY];
    uint8_t data[VIDEOSEND_HISTORY][VIDEOSEND_SLOT_SIZE];
};

typedef struct
{
    videosend_t *s;
    const videosend_stream_t *stream;
    uint32_t next_index;
    uint32_t count;
    uint32_t timestamp;
    bool overflow;
} packet_writer_t;

static void put_be16(uint8_t *p, uint16_t v)
{
    p[0] = v >> 8;
    p[1] = v;
}

static void put_be24(uint8_t *p, uint32_t v)
{
    p[0] = v >> 16;
    put_be16(p + 1, v);
}

static void put_be32(uint8_t *p, uint32_t v)
{
    put_be16(p, v >> 16);
    put_be16(p + 2, v);
}

videosend_t *videosend_new(const uint8_t *key, const uint8_t *salt, const uint8_t *auth)
{
    videosend_t *s = calloc(1, sizeof(*s));
    if (s == NULL)
        return NULL;
    memcpy(s->salt, salt, SALT_SIZE);
    s->segmentation = true;
    s->aes = EVP_CIPHER_CTX_new();
    s->hmac = HMAC_CTX_new();
    if (s->aes == NULL || s->hmac == NULL ||
        EVP_EncryptInit_ex(s->aes, EVP_aes_128_ctr(), NULL, key, NULL) != 1 ||
        HMAC_Init_ex(s->hmac, auth, AUTH_KEY_SIZE, EVP_sha1(), NULL) != 1)
    {
        videosend_free(s);
        return NULL;
    }
    return s;
}

void videosend_free(videosend_t *s)
{
    if (s == NULL)
        return;
    EVP_CIPHER_CTX_free(s->aes);
    HMAC_CTX_free(s->hmac);
    free(s);
}

static uint8_t *put_extension(uint8_t *p, uint8_t id, uint32_t value)
{
    p[0] = (uint8_t)(id << 4 | 2);
    put_be24(p + 1, value);
    return p + RTP_EXTENSION_SIZE;
}

static uint8_t *begin_packet(packet_writer_t *w, uint32_t payload_len)
{
    if (w->count >= VIDEOSEND_HISTORY)
    {
        w->overflow = true;
        return NULL;
    }
    uint32_t index = w->next_index++;
    w->count++;
    uint32_t slot = index % VIDEOSEND_HISTORY;
    const videosend_stream_t *stream = w->stream;
    uint8_t *packet = w->s->data[slot];
    packet[0] = 0x80;
    packet[1] = stream->payload_type;
    put_be16(packet + 2, (uint16_t)index);
    put_be32(packet + 4, w->timestamp);
    put_be32(packet + 8, stream->ssrc);
    uint8_t *p = packet + RTP_HEADER_SIZE;
    uint8_t send_time_offset = 0;
    uint16_t extensions = (stream->playout_delay_id != 0) + (stream->abs_send_time_id != 0);
    if (extensions > 0)
    {
        packet[0] |= 0x10;
        put_be16(p, 0xBEDE);
        put_be16(p + 2, extensions);
        p += RTP_EXTENSION_HEADER_SIZE;
        if (stream->playout_delay_id != 0)
            p = put_extension(p, stream->playout_delay_id, stream->playout_delay_max);
        if (stream->abs_send_time_id != 0)
        {
            send_time_offset = (uint8_t)(p + 1 - packet);
            p = put_extension(p, stream->abs_send_time_id, 0);
        }
    }
    w->s->info[slot] = (packet_info_t){.index = index,
                                       .header_len = (uint16_t)(p - packet),
                                       .payload_len = (uint16_t)payload_len,
                                       .send_time_offset = send_time_offset,
                                       .used = true};
    return p;
}

static void packetize_nal(packet_writer_t *w, bool h265, const uint8_t *nal, uint32_t len)
{
    uint32_t nal_header = h265 ? 2 : 1;
    if (len <= nal_header)
        return;
    uint8_t type = h265 ? (nal[0] >> 1) & 0x3f : nal[0] & 0x1f;
    if (!h265 && (type == 9 || type == 12))
        return;

    if (len <= MAX_PAYLOAD_SIZE)
    {
        uint8_t *p = begin_packet(w, len);
        if (p != NULL)
            memcpy(p, nal, len);
        return;
    }

    const uint32_t fragment_size = MAX_PAYLOAD_SIZE - nal_header - 1;
    const uint8_t *data = nal + nal_header;
    uint32_t left = len - nal_header;
    bool first = true;
    while (left > 0)
    {
        uint32_t n = left < fragment_size ? left : fragment_size;
        uint8_t *p = begin_packet(w, n + nal_header + 1);
        if (p == NULL)
            return;
        if (h265)
        {
            *p++ = (nal[0] & 0x81) | (49 << 1);
            *p++ = nal[1];
        }
        else
        {
            *p++ = (nal[0] & 0x60) | 28;
        }
        *p++ = (first ? 0x80 : 0) | (n == left ? 0x40 : 0) | type;
        memcpy(p, data, n);
        data += n;
        left -= n;
        first = false;
    }
}

static const uint8_t *find_start_code(const uint8_t *p, const uint8_t *end)
{
    while (end - p >= 3)
    {
        if (p[2] > 1)
            p += 3;
        else if (p[2] == 1 && p[1] == 0 && p[0] == 0)
            return p;
        else
            p++;
    }
    return end;
}

int videosend_packetize(videosend_t *s, const videosend_stream_t *stream, const uint8_t *frame, uint32_t len,
                        uint32_t first_index, uint32_t timestamp)
{
    packet_writer_t w = {.s = s, .stream = stream, .next_index = first_index, .timestamp = timestamp};
    const uint8_t *end = frame + len;
    const uint8_t *start = find_start_code(frame, end);
    while (start < end)
    {
        const uint8_t *nal = start + 3;
        const uint8_t *next = find_start_code(nal, end);
        const uint8_t *nal_end = next;
        while (nal_end > nal && nal_end[-1] == 0)
            nal_end--;
        packetize_nal(&w, stream->h265, nal, (uint32_t)(nal_end - nal));
        start = next;
    }
    if (w.overflow)
        return -1;
    if (w.count > 0)
        s->data[(w.next_index - 1) % VIDEOSEND_HISTORY][1] |= 0x80;
    return (int)w.count;
}

static packet_info_t *find_packet(videosend_t *s, uint32_t index)
{
    packet_info_t *info = &s->info[index % VIDEOSEND_HISTORY];
    return info->used && info->index == index ? info : NULL;
}

const uint8_t *videosend_payload(videosend_t *s, uint32_t index, uint32_t *len)
{
    packet_info_t *info = find_packet(s, index);
    if (info == NULL)
        return NULL;
    *len = info->payload_len;
    return s->data[index % VIDEOSEND_HISTORY] + info->header_len;
}

void videosend_forget(videosend_t *s, uint32_t index)
{
    packet_info_t *info = find_packet(s, index);
    if (info != NULL)
        info->used = false;
}

// abs_send_time is the wall clock as 6 bits of seconds and 18 bits of
// fraction.
static uint32_t abs_send_time(void)
{
    struct timespec now;
    clock_gettime(CLOCK_REALTIME, &now);
    return ((uint32_t)now.tv_sec & 0x3f) << 18 | (uint32_t)(((uint64_t)now.tv_nsec << 18) / 1000000000);
}

static bool seal(videosend_t *s, uint32_t index, uint32_t send_time)
{
    packet_info_t *info = find_packet(s, index);
    if (info == NULL)
        return false;
    uint8_t *packet = s->data[index % VIDEOSEND_HISTORY];
    uint8_t *payload = packet + info->header_len;
    if (info->send_time_offset != 0)
        put_be24(packet + info->send_time_offset, send_time);

    uint8_t iv[16] = {0};
    memcpy(iv, s->salt, SALT_SIZE);
    for (int i = 0; i < 4; i++)
        iv[4 + i] ^= packet[8 + i];
    uint8_t position[6];
    put_be32(position, index >> 16);
    put_be16(position + 4, (uint16_t)index);
    for (int i = 0; i < 6; i++)
        iv[8 + i] ^= position[i];

    int out_len;
    uint8_t tag[EVP_MAX_MD_SIZE];
    unsigned tag_len;
    if (EVP_EncryptInit_ex(s->aes, NULL, NULL, NULL, iv) != 1 ||
        EVP_EncryptUpdate(s->aes, payload, &out_len, payload, info->payload_len) != 1 ||
        HMAC_Init_ex(s->hmac, NULL, 0, NULL, NULL) != 1 ||
        HMAC_Update(s->hmac, packet, info->header_len + info->payload_len) != 1 ||
        HMAC_Update(s->hmac, position, 4) != 1 || HMAC_Final(s->hmac, tag, &tag_len) != 1)
        return false;
    memcpy(payload + info->payload_len, tag, AUTH_TAG_SIZE);
    info->sealed = true;
    return true;
}

static uint32_t sealed_len(const packet_info_t *info)
{
    return info->header_len + info->payload_len + AUTH_TAG_SIZE;
}

static int send_message(int fd, const struct msghdr *msg)
{
    for (;;)
    {
        if (sendmsg(fd, msg, MSG_NOSIGNAL) >= 0)
            return 0;
        if (errno == EINTR)
            continue;
        if (errno != EAGAIN && errno != EWOULDBLOCK)
            return errno;
        struct pollfd writable = {.fd = fd, .events = POLLOUT};
        if (poll(&writable, 1, SEND_TIMEOUT_MS) == 0)
            return EAGAIN;
    }
}

static int send_batch(videosend_t *s, int fd, const struct sockaddr *addr, socklen_t addr_len, uint32_t first,
                      uint32_t count)
{
    struct iovec iov[BATCH];
    for (uint32_t i = 0; i < count; i++)
    {
        uint32_t slot = (first + i) % VIDEOSEND_HISTORY;
        iov[i] = (struct iovec){.iov_base = s->data[slot], .iov_len = sealed_len(&s->info[slot])};
    }

    int result = 0;
    bool segmentation = s->segmentation;
    bool rejected = false;
    uint32_t i = 0;
    while (i < count)
    {
        uint32_t n = 1;
        while (segmentation && i + n < count && iov[i + n].iov_len <= iov[i].iov_len &&
               iov[i + n - 1].iov_len == iov[i].iov_len)
            n++;

        struct msghdr msg = {
            .msg_name = (void *)addr, .msg_namelen = addr_len, .msg_iov = &iov[i], .msg_iovlen = n};
        union
        {
            char buf[CMSG_SPACE(sizeof(uint16_t))];
            struct cmsghdr align;
        } control;
        if (n > 1)
        {
            memset(&control, 0, sizeof(control));
            msg.msg_control = control.buf;
            msg.msg_controllen = sizeof(control.buf);
            struct cmsghdr *cmsg = CMSG_FIRSTHDR(&msg);
            cmsg->cmsg_level = IPPROTO_UDP;
            cmsg->cmsg_type = UDP_SEGMENT;
            cmsg->cmsg_len = CMSG_LEN(sizeof(uint16_t));
            uint16_t segment = (uint16_t)iov[i].iov_len;
            memcpy(CMSG_DATA(cmsg), &segment, sizeof(segment));
        }
        int err = send_message(fd, &msg);
        if (err != 0 && err != EAGAIN && n > 1)
        {
            // Retry this batch as single packets, the next batch may segment again.
            segmentation = false;
            rejected = err == EINVAL || err == EIO || err == EOPNOTSUPP;
            continue;
        }
        if (err != 0)
            result = err;
        else if (rejected)
            s->segmentation = false; // Single packets pass, so segmentation itself is unusable.
        i += n;
    }
    return result;
}

int videosend_send(videosend_t *s, int fd, const struct sockaddr *addr, socklen_t addr_len, uint32_t first_index,
                   uint32_t count)
{
    int result = 0;
    for (uint32_t done = 0; done < count;)
    {
        uint32_t n = count - done < BATCH ? count - done : BATCH;
        uint32_t send_time = abs_send_time();
        for (uint32_t i = 0; i < n; i++)
        {
            if (!seal(s, first_index + done + i, send_time))
                return EINVAL;
        }
        int err = send_batch(s, fd, addr, addr_len, first_index + done, n);
        if (err != 0)
            result = err;
        done += n;
    }
    return result;
}

int videosend_resend(videosend_t *s, int fd, const struct sockaddr *addr, socklen_t addr_len, uint16_t sequence)
{
    uint32_t slot = sequence % VIDEOSEND_HISTORY;
    packet_info_t *info = &s->info[slot];
    if (!info->used || !info->sealed || (uint16_t)info->index != sequence)
        return ENOENT;
    struct iovec iov = {.iov_base = s->data[slot], .iov_len = sealed_len(info)};
    struct msghdr msg = {.msg_name = (void *)addr, .msg_namelen = addr_len, .msg_iov = &iov, .msg_iovlen = 1};
    return send_message(fd, &msg);
}
