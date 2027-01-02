#ifndef VIDEO_DAEMON_CTRL_H
#define VIDEO_DAEMON_CTRL_H

#include <stdbool.h>
#include <stdint.h>
#include <sys/types.h>

typedef struct
{
    bool ready;
    uint8_t streaming;
    const char *error;
    u_int16_t width;
    u_int16_t height;
    double frame_per_second;
} jetkvm_video_state_t;

typedef void (jetkvm_video_state_handler_t)(jetkvm_video_state_t *state);
typedef void (jetkvm_log_handler_t)(int level, const char *filename, const char *funcname, int line, const char *message);
typedef void (jetkvm_rpc_handler_t)(const char *method, const char *params);
typedef void (jetkvm_video_handler_t)(const uint8_t *frame, ssize_t len, uint64_t pts_us, int codec);
typedef void (jetkvm_jpeg_handler_t)(const uint8_t *frame, ssize_t len, uint64_t pts_us);
typedef void (jetkvm_indev_handler_t)(int code);

void jetkvm_set_log_handler(jetkvm_log_handler_t *handler);
void jetkvm_set_video_handler(jetkvm_video_handler_t *handler);
void jetkvm_set_jpeg_handler(jetkvm_jpeg_handler_t *handler);
void jetkvm_set_indev_handler(jetkvm_indev_handler_t *handler);
void jetkvm_set_rpc_handler(jetkvm_rpc_handler_t *handler);
void jetkvm_call_rpc_handler(const char *method, const char *params);
void jetkvm_set_video_state_handler(jetkvm_video_state_handler_t *handler);
void jetkvm_crash();

void jetkvm_ui_set_var(const char *name, const char *value);
const char *jetkvm_ui_get_var(const char *name);

void jetkvm_ui_init(u_int16_t rotation);
uint32_t jetkvm_ui_tick();


void jetkvm_ui_set_rotation(u_int16_t rotation);
const char *jetkvm_ui_get_current_screen();
void jetkvm_ui_load_screen(const char *obj_name);
int jetkvm_ui_set_text(const char *obj_name, const char *text);
void jetkvm_ui_set_image(const char *obj_name, const char *image_name);
void jetkvm_ui_add_state(const char *obj_name, const char *state_name);
void jetkvm_ui_clear_state(const char *obj_name, const char *state_name);
void jetkvm_ui_fade_in(const char *obj_name, u_int32_t duration);
void jetkvm_ui_fade_out(const char *obj_name, u_int32_t duration);
void jetkvm_ui_set_opacity(const char *obj_name, u_int8_t opacity);
int jetkvm_ui_add_flag(const char *obj_name, const char *flag_name);
int jetkvm_ui_clear_flag(const char *obj_name, const char *flag_name);

const char *jetkvm_ui_get_lvgl_version();

const char *jetkvm_ui_event_code_to_name(int code);

int jetkvm_video_init(float quality_factor);
void jetkvm_video_shutdown();
void jetkvm_video_start();
void jetkvm_video_stop();
void jetkvm_video_request_keyframe();
uint8_t jetkvm_video_get_streaming_status();
int jetkvm_video_set_quality_factor(float quality_factor);
float jetkvm_video_get_quality_factor();
int jetkvm_video_set_codec_type(int codec_type);
int jetkvm_video_get_codec_type();
int jetkvm_video_set_edid(const char *edid_hex);
char *jetkvm_video_get_edid_hex();
char *jetkvm_video_log_status();
#define JETKVM_VIDEO_SNAPSHOT_OK 0
#define JETKVM_VIDEO_SNAPSHOT_NO_FRAME -1
#define JETKVM_VIDEO_SNAPSHOT_BAD_REGION -2
#define JETKVM_VIDEO_SNAPSHOT_FAILED -3

// The size of a snapshot when the request gives no maximum.
#define JETKVM_VIDEO_SNAPSHOT_DEFAULT_WIDTH 1280
#define JETKVM_VIDEO_SNAPSHOT_DEFAULT_HEIGHT 720
// The largest snapshot of any request; larger captures are scaled down.
#define JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH 1920
#define JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT 1920

typedef struct
{
    uint32_t crop_x, crop_y, crop_width, crop_height;
    // The snapshot is scaled down to fit max_width x max_height. 0: the
    // default size.
    uint32_t max_width, max_height;
    bool fingerprint_only;
    int timeout_ms;
    uint8_t *out;
} jetkvm_video_snapshot_request_t;

// The largest width and height of the snapshot of a request.
static inline uint32_t jetkvm_video_snapshot_max_width(const jetkvm_video_snapshot_request_t *request)
{
    uint32_t width = request->max_width != 0 ? request->max_width : JETKVM_VIDEO_SNAPSHOT_DEFAULT_WIDTH;
    return width > JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH ? JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH : width;
}

static inline uint32_t jetkvm_video_snapshot_max_height(const jetkvm_video_snapshot_request_t *request)
{
    uint32_t height = request->max_height != 0 ? request->max_height : JETKVM_VIDEO_SNAPSHOT_DEFAULT_HEIGHT;
    return height > JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT ? JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT : height;
}

// The size of the out buffer of a request: a snapshot of the default size
// needs no more than it did before a request could ask for a larger one.
static inline uint32_t jetkvm_video_snapshot_max_bytes(const jetkvm_video_snapshot_request_t *request)
{
    return jetkvm_video_snapshot_max_width(request) * jetkvm_video_snapshot_max_height(request);
}

typedef struct
{
    uint32_t len;
    uint32_t source_width, source_height;
    uint32_t width, height;
    uint64_t fingerprint;
} jetkvm_video_snapshot_result_t;

int jetkvm_video_snapshot(const jetkvm_video_snapshot_request_t *request, jetkvm_video_snapshot_result_t *result);

#define JETKVM_VIDEO_JPEG_MAX_BYTES (1920 * 1080)

void jetkvm_video_set_jpeg_stream(bool enabled, uint32_t fps, uint32_t quality);
int jetkvm_video_set_transport(int sock_fd, int ring_fd);
jetkvm_video_state_t *jetkvm_video_get_status();

void video_report_format(bool ready, const char *error, u_int16_t width, u_int16_t height, double frame_per_second);
void video_send_format_report();
int video_send_frame(const uint8_t *frame, ssize_t len, uint64_t pts_us, int codec);
int video_send_jpeg(const uint8_t *frame, ssize_t len, uint64_t pts_us);



#endif //VIDEO_DAEMON_CTRL_H
