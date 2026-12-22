#ifndef JETKVM_VIDEOSEND_PACKETIZER_H
#define JETKVM_VIDEOSEND_PACKETIZER_H

#include <stdbool.h>
#include <stdint.h>
#include <sys/socket.h>

#define VIDEOSEND_HISTORY 1024
#define VIDEOSEND_SLOT_SIZE 1216

typedef struct videosend videosend_t;

videosend_t *videosend_new(const uint8_t *key, const uint8_t *salt, const uint8_t *auth);
void videosend_free(videosend_t *s);

int videosend_packetize(videosend_t *s, bool h265, const uint8_t *frame, uint32_t len, uint32_t first_index,
                        uint32_t timestamp, uint32_t ssrc, uint8_t payload_type, uint8_t playout_delay_id);
const uint8_t *videosend_payload(videosend_t *s, uint32_t index, uint32_t *len);
void videosend_forget(videosend_t *s, uint32_t index);
int videosend_send(videosend_t *s, int fd, const struct sockaddr *addr, socklen_t addr_len, uint32_t first_index,
                   uint32_t count, uint32_t pace_us);
int videosend_resend(videosend_t *s, int fd, const struct sockaddr *addr, socklen_t addr_len, uint16_t sequence);

#endif
