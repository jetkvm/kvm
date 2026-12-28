#define _POSIX_C_SOURCE 200809L
#include <unistd.h>
#include <time.h>
#include <rk_type.h>
#include <rk_mpi_venc.h>
#include <rk_mpi_sys.h>
#include <string.h>
#include <rk_debug.h>
#include <malloc.h>
#include <stdbool.h>
#include <rk_mpi_mb.h>
#include <fcntl.h>
#include <linux/videodev2.h>
#include <linux/dma-buf.h>
#include <sys/ioctl.h>
#include <errno.h>
#include <unistd.h>
#include <stdatomic.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <arpa/inet.h>
#include <rk_mpi_mmz.h>
#include <pthread.h>
#include <sched.h>
#include <sys/eventfd.h>
#include <poll.h>
#include <stdlib.h>
#include <assert.h>
#include <sys/un.h>
#include <sys/socket.h>
#include "video.h"
#include "video_ring.h"
#include "ctrl.h"
#include "log.h"

#define VIDEO_DEV "/dev/video0"
#define SUB_DEV "/dev/v4l-subdev2"
#define SLEEP_MODE_FILE "/sys/devices/platform/ff470000.i2c/i2c-4/4-000f/sleep_mode"

#define SIGNAL_LOCK_TIMEOUT_US 1000000
#define STALL_US 100000
#define STALL_POLL_MS 20
#define NEW_MODE_STABLE_MS 80

#define RK_ALIGN(x, a) (((x) + (a)-1) & ~((a)-1))
#define RK_ALIGN_2(x) RK_ALIGN(x, 2)
#define RK_ALIGN_16(x) RK_ALIGN(x, 16)
#define RK_ALIGN_32(x) RK_ALIGN(x, 32)

// The capture driver lays rows out at its own stride, which is the frame
// width rather than a 16-pixel multiple; the encoder has to read rows at
// that stride or a width such as 1080 shears into diagonal bands. The
// encoder takes a stride only when it is a multiple of 16 bytes (8 YUYV
// pixels); for a width such as 1366 it keeps the aligned value it always
// used, and that width shears as before instead of producing nothing.
static uint32_t capture_stride_px = 0;

static uint32_t venc_vir_width(uint32_t width)
{
    if (capture_stride_px >= width && capture_stride_px % 8 == 0)
        return capture_stride_px;
    return RK_ALIGN_16(width);
}

int sub_dev_fd = -1;
static int stop_event_fd = -1;
static int stall_event_fd = -1;
#define VENC_CHANNEL 0
MB_POOL memPool = MB_INVALID_POOLID;

bool sleep_mode_available = false;
bool should_exit = false;
float quality_factor = 1.0f;
int codec_type = 0;
static atomic_int venc_codec_type = 0;
static atomic_uint venc_width = 0;
static atomic_uint venc_height = 0;

static void *venc_read_stream(void *arg);

#define KEYFRAME_INTERVAL_SECONDS 10

RK_U64 get_us()
{
    struct timespec time = {0, 0};
    clock_gettime(CLOCK_MONOTONIC, &time);
    return (RK_U64)time.tv_sec * 1000000 + (RK_U64)time.tv_nsec / 1000; /* microseconds */
}

static bool ensure_sleep_mode_disabled()
{
    if (!sleep_mode_available)
        return false;

    int fd = open(SLEEP_MODE_FILE, O_RDWR);
    if (fd < 0)
    {
        log_error("Failed to open sleep mode file: %s", strerror(errno));
        return false;
    }
    char mode = '0';
    bool asleep = read(fd, &mode, 1) == 1 && mode != '0';
    if (asleep)
    {
        log_info("waking the capture chip");
        lseek(fd, 0, SEEK_SET);
        if (write(fd, "0", 1) != 1)
            log_error("Failed to wake the capture chip: %s", strerror(errno));
    }
    close(fd);
    return asleep;
}

static void detect_sleep_mode()
{
    if (access(SLEEP_MODE_FILE, F_OK) != 0) {
        sleep_mode_available = false;
        return;
    }
    sleep_mode_available = true;
    ensure_sleep_mode_disabled();
}

double calculate_bitrate(float bitrate_factor, int width, int height)
{
    const int32_t base_bitrate_high = 4000;
    const int32_t base_bitrate_low = 512;

    double pixels = (double)width * height;
    double ref_pixels = 1920.0 * 1080.0;

    double scale_factor = pixels / ref_pixels;

    int32_t base_bitrate = base_bitrate_low + (int32_t)((base_bitrate_high - base_bitrate_low) * bitrate_factor);

    int32_t bitrate = (int32_t)(base_bitrate * scale_factor);

    const int32_t min_bitrate = 200;
    if (bitrate < min_bitrate)
    {
        bitrate = min_bitrate;
    }

    return bitrate;
}

static bool is_hd_video(RK_U32 height)
{
    return height > 576;
}

static COLOR_GAMUT_E color_gamut_for_height(RK_U32 height)
{
    return is_hd_video(height) ? COLOR_GAMUT_BT709 : COLOR_GAMUT_BT601;
}

static void set_v4l2_yuv_colorimetry(struct v4l2_pix_format_mplane *pix, RK_U32 height)
{
    if (is_hd_video(height))
    {
        pix->colorspace = V4L2_COLORSPACE_REC709;
        pix->ycbcr_enc = V4L2_YCBCR_ENC_709;
    }
    else
    {
        pix->colorspace = V4L2_COLORSPACE_SMPTE170M;
        pix->ycbcr_enc = V4L2_YCBCR_ENC_601;
    }

    pix->quantization = V4L2_QUANTIZATION_LIM_RANGE;
    pix->xfer_func = V4L2_XFER_FUNC_709;
}

static void configure_vui_video_signal(VENC_VUI_VIDEO_SIGNAL_S *video_signal, RK_U32 height)
{
    memset(video_signal, 0, sizeof(VENC_VUI_VIDEO_SIGNAL_S));
    video_signal->video_signal_type_present_flag = 1;
    video_signal->video_format = 5; // unspecified
    video_signal->video_full_range_flag = 0; // YUV video levels: black=16, white=235
    video_signal->colour_description_present_flag = 1;

    if (is_hd_video(height))
    {
        video_signal->colour_primaries = 1; // BT.709
        video_signal->transfer_characteristics = 1; // BT.709
        video_signal->matrix_coefficients = 1; // BT.709
    }
    else
    {
        video_signal->colour_primaries = 6; // SMPTE 170M
        video_signal->transfer_characteristics = 6; // SMPTE 170M
        video_signal->matrix_coefficients = 6; // SMPTE 170M
    }
}

static void set_venc_bitrate(VENC_CHN_ATTR_S *attr, RK_U32 bitrate, RK_U32 max_bitrate)
{
    RK_U32 min_bitrate = bitrate / 2 < 2 ? 2 : bitrate / 2;
    if (attr->stVencAttr.enType == RK_VIDEO_ID_HEVC)
    {
        attr->stRcAttr.stH265Vbr.u32BitRate = bitrate;
        attr->stRcAttr.stH265Vbr.u32MaxBitRate = max_bitrate;
        attr->stRcAttr.stH265Vbr.u32MinBitRate = min_bitrate;
    }
    else
    {
        attr->stRcAttr.stH264Vbr.u32BitRate = bitrate;
        attr->stRcAttr.stH264Vbr.u32MaxBitRate = max_bitrate;
        attr->stRcAttr.stH264Vbr.u32MinBitRate = min_bitrate;
    }
}

static void populate_venc_attr(VENC_CHN_ATTR_S *stAttr, int codec, RK_U32 bitrate, RK_U32 max_bitrate, RK_U32 width, RK_U32 height, RK_U32 fps)
{
    memset(stAttr, 0, sizeof(VENC_CHN_ATTR_S));

    RK_U32 gop = (fps > 0 ? fps : 60) * KEYFRAME_INTERVAL_SECONDS;

    if (codec == 1) {
        // H.265 (HEVC)
        stAttr->stRcAttr.enRcMode = VENC_RC_MODE_H265VBR;
        stAttr->stRcAttr.stH265Vbr.u32Gop = gop;
        stAttr->stRcAttr.stH265Vbr.u32StatTime = 2;
        stAttr->stRcAttr.stH265Vbr.u32SrcFrameRateNum = fps;
        stAttr->stRcAttr.stH265Vbr.u32SrcFrameRateDen = 1;
        stAttr->stRcAttr.stH265Vbr.fr32DstFrameRateNum = fps;
        stAttr->stRcAttr.stH265Vbr.fr32DstFrameRateDen = 1;
        stAttr->stVencAttr.enType = RK_VIDEO_ID_HEVC;
        stAttr->stVencAttr.u32Profile = H265E_PROFILE_MAIN;
    } else {
        // H.264 (AVC)
        stAttr->stRcAttr.enRcMode = VENC_RC_MODE_H264VBR;
        stAttr->stRcAttr.stH264Vbr.u32Gop = gop;
        stAttr->stRcAttr.stH264Vbr.u32StatTime = 2;
        stAttr->stRcAttr.stH264Vbr.u32SrcFrameRateNum = fps;
        stAttr->stRcAttr.stH264Vbr.u32SrcFrameRateDen = 1;
        stAttr->stRcAttr.stH264Vbr.fr32DstFrameRateNum = fps;
        stAttr->stRcAttr.stH264Vbr.fr32DstFrameRateDen = 1;
        stAttr->stVencAttr.enType = RK_VIDEO_ID_AVC;
        stAttr->stVencAttr.u32Profile = H264E_PROFILE_HIGH;
    }

    set_venc_bitrate(stAttr, bitrate, max_bitrate);
    stAttr->stVencAttr.enPixelFormat = RK_FMT_YUV422_YUYV;
    stAttr->stVencAttr.u32PicWidth = width;
    stAttr->stVencAttr.u32PicHeight = height;
    stAttr->stVencAttr.u32VirWidth = venc_vir_width(width);
    stAttr->stVencAttr.u32VirHeight = RK_ALIGN_16(height);
    stAttr->stVencAttr.u32StreamBufCnt = 3;
    stAttr->stVencAttr.u32BufSize = width * height * 3 / 2;
    stAttr->stVencAttr.enMirror = MIRROR_NONE;
}

static void venc_configure_limited_range_vui(int codec, RK_U32 height)
{
    int32_t ret;

    if (codec == 1)
    {
        VENC_H265_VUI_S stH265Vui;
        memset(&stH265Vui, 0, sizeof(VENC_H265_VUI_S));
        ret = RK_MPI_VENC_GetH265Vui(VENC_CHANNEL, &stH265Vui);
        if (ret != RK_SUCCESS)
        {
            log_warn("RK_MPI_VENC_GetH265Vui failed: %#x", ret);
            return;
        }
        configure_vui_video_signal(&stH265Vui.stVuiVideoSignal, height);
        ret = RK_MPI_VENC_SetH265Vui(VENC_CHANNEL, &stH265Vui);
        if (ret != RK_SUCCESS)
        {
            log_warn("RK_MPI_VENC_SetH265Vui failed: %#x", ret);
            return;
        }
    }
    else
    {
        VENC_H264_VUI_S stH264Vui;
        memset(&stH264Vui, 0, sizeof(VENC_H264_VUI_S));
        ret = RK_MPI_VENC_GetH264Vui(VENC_CHANNEL, &stH264Vui);
        if (ret != RK_SUCCESS)
        {
            log_warn("RK_MPI_VENC_GetH264Vui failed: %#x", ret);
            return;
        }
        configure_vui_video_signal(&stH264Vui.stVuiVideoSignal, height);
        ret = RK_MPI_VENC_SetH264Vui(VENC_CHANNEL, &stH264Vui);
        if (ret != RK_SUCCESS)
        {
            log_warn("RK_MPI_VENC_SetH264Vui failed: %#x", ret);
            return;
        }
    }

    log_info("configured VENC VUI as limited-range %s", is_hd_video(height) ? "BT.709" : "BT.601");
}

pthread_t *venc_read_thread = NULL;
volatile bool venc_running = false;
static pthread_mutex_t venc_mutex = PTHREAD_MUTEX_INITIALIZER;

#define ENCODE_LEAD_WINDOW 64
#define ENCODE_LEAD_GUARD_US 1000
#define ENCODE_LEAD_MAX_JITTER_US 1000
#define ENCODE_LEAD_SETTLE_FRAMES 8

typedef struct
{
    RK_U64 values[ENCODE_LEAD_WINDOW];
    unsigned count;
} min_window_t;

static void min_window_add(min_window_t *window, RK_U64 value)
{
    window->values[window->count++ % ENCODE_LEAD_WINDOW] = value;
}

static RK_U64 min_window_get(const min_window_t *window)
{
    unsigned n = window->count < ENCODE_LEAD_WINDOW ? window->count : ENCODE_LEAD_WINDOW;
    RK_U64 result = UINT64_MAX;
    for (unsigned i = 0; i < n; i++)
    {
        if (window->values[i] < result)
            result = window->values[i];
    }
    return result;
}

#define ENCODE_SENT_SLOTS 16
static _Atomic RK_U64 encode_sent_pts[ENCODE_SENT_SLOTS];
static _Atomic RK_U64 encode_sent_us[ENCODE_SENT_SLOTS];
static _Atomic RK_U64 encode_min_us;

static RK_U64 encode_sent_at(RK_U64 pts)
{
    for (int i = 0; i < ENCODE_SENT_SLOTS; i++)
    {
        if (atomic_load(&encode_sent_pts[i]) == pts)
            return atomic_load(&encode_sent_us[i]);
    }
    return 0;
}

static void set_realtime_priority(const char *name)
{
    struct sched_param param = {.sched_priority = 20};
    int err = pthread_setschedparam(pthread_self(), SCHED_FIFO, &param);
    if (err != 0)
        log_warn("failed to raise the priority of the %s thread: %s", name, strerror(err));
}

static int32_t send_frame(VIDEO_FRAME_INFO_S *frame, MB_BLK blk, RK_U64 pts, uint32_t num)
{
    frame->stVFrame.pMbBlk = blk;
    frame->stVFrame.u32TimeRef = num;
    frame->stVFrame.u64PTS = pts;
    atomic_store(&encode_sent_us[num % ENCODE_SENT_SLOTS], get_us());
    atomic_store(&encode_sent_pts[num % ENCODE_SENT_SLOTS], pts);
    int32_t ret = RK_MPI_VENC_SendFrame(VENC_CHANNEL, frame, 2000);
    if (ret != RK_SUCCESS)
    {
        log_warn("RK_MPI_VENC_SendFrame failed, trying again: %#x", ret);
        usleep(1000);
        ret = RK_MPI_VENC_SendFrame(VENC_CHANNEL, frame, 2000);
    }
    if (ret != RK_SUCCESS)
    {
        log_error("RK_MPI_VENC_SendFrame failed: %#x", ret);
        return ret;
    }
    return ret;
}

typedef struct
{
    RK_U64 start_us;
    RK_U64 last_start_us;
    uint32_t last_sequence;
    RK_U64 period_us;
    unsigned settled;
    min_window_t scanout;
} frame_clock_t;

static void frame_clock_update(frame_clock_t *clock, RK_U64 start_us, RK_U64 done_us, uint32_t sequence)
{
    uint32_t frames = sequence - clock->last_sequence;
    RK_U64 last = clock->last_start_us;
    clock->last_start_us = start_us;
    clock->last_sequence = sequence;
    if (done_us > start_us)
        min_window_add(&clock->scanout, done_us - start_us);
    if (last == 0 || start_us <= last || frames == 0 || frames > 4)
    {
        clock->settled = 0;
        clock->start_us = start_us;
        return;
    }
    RK_S64 measured = (RK_S64)(start_us - last) / frames;
    if (clock->period_us == 0 || llabs(measured - (RK_S64)clock->period_us) > 2 * ENCODE_LEAD_MAX_JITTER_US)
    {
        clock->period_us = measured;
        clock->start_us = start_us;
        clock->settled = 0;
        return;
    }
    clock->period_us += (measured - (RK_S64)clock->period_us) / 16;
    RK_S64 error = (RK_S64)start_us - (RK_S64)(clock->start_us + clock->period_us * frames);
    if (llabs(error) > ENCODE_LEAD_MAX_JITTER_US)
    {
        clock->start_us = start_us;
        clock->settled = 0;
        return;
    }
    clock->start_us += clock->period_us * frames + error / 8;
    clock->settled++;
}

static bool frame_clock_next_encode(const frame_clock_t *clock, RK_U64 *encode_at)
{
    RK_U64 encode_us = atomic_load(&encode_min_us);
    RK_U64 scanout_us = min_window_get(&clock->scanout);
    if (clock->settled < ENCODE_LEAD_SETTLE_FRAMES || encode_us == 0 || encode_us > scanout_us)
        return false;
    *encode_at = clock->start_us + clock->period_us + scanout_us + ENCODE_LEAD_GUARD_US - encode_us;
    return true;
}
static bool venc_update_bitrate(void);

static int32_t venc_start(int32_t bitrate, int32_t max_bitrate, int32_t width, int32_t height, int32_t fps)
{
    int32_t ret;
    VENC_CHN_ATTR_S stAttr;
    int codec = codec_type;
    venc_codec_type = codec;
    venc_width = (unsigned int)width;
    venc_height = (unsigned int)height;
    populate_venc_attr(&stAttr, codec, bitrate, max_bitrate, width, height, fps);

    ret = RK_MPI_VENC_CreateChn(VENC_CHANNEL, &stAttr);
    if (ret < 0)
    {
        RK_LOGE("error RK_MPI_VENC_CreateChn, %d", ret);
        return ret;
    }

    venc_configure_limited_range_vui(codec, height);

    VENC_RECV_PIC_PARAM_S stRecvParam;
    memset(&stRecvParam, 0, sizeof(VENC_RECV_PIC_PARAM_S));
    stRecvParam.s32RecvPicNum = -1;
    ret = RK_MPI_VENC_StartRecvFrame(VENC_CHANNEL, &stRecvParam);
    if (ret < 0)
    {
        RK_LOGE("error RK_MPI_VENC_StartRecvFrame, %d", ret);
        return ret;
    }

    atomic_store(&encode_min_us, 0);
    pthread_mutex_lock(&venc_mutex);
    venc_running = true;
    pthread_mutex_unlock(&venc_mutex);
    if ((int32_t)calculate_bitrate(quality_factor, width, height) != bitrate)
        venc_update_bitrate();
    venc_read_thread = malloc(sizeof(pthread_t));
    if (pthread_create(venc_read_thread, NULL, venc_read_stream, NULL) != 0)
    {
        RK_LOGE("Failed to create venc_read_thread");
        return RK_FAILURE;
    }

    return RK_SUCCESS;
}

static bool venc_update_bitrate(void)
{
    pthread_mutex_lock(&venc_mutex);
    if (!venc_running)
    {
        pthread_mutex_unlock(&venc_mutex);
        return true;
    }
    VENC_CHN_ATTR_S attr;
    int32_t ret = RK_MPI_VENC_GetChnAttr(VENC_CHANNEL, &attr);
    if (ret == RK_SUCCESS)
    {
        uint32_t bitrate = calculate_bitrate(quality_factor, attr.stVencAttr.u32PicWidth, attr.stVencAttr.u32PicHeight);
        set_venc_bitrate(&attr, bitrate, bitrate * 3 / 2);
        ret = RK_MPI_VENC_SetChnAttr(VENC_CHANNEL, &attr);
    }
    pthread_mutex_unlock(&venc_mutex);
    if (ret != RK_SUCCESS)
        log_warn("cannot change the bitrate of the running encoder: %#x", ret);
    return ret == RK_SUCCESS;
}

void video_request_keyframe()
{
    if (!venc_running)
    {
        return;
    }
    int32_t ret = RK_MPI_VENC_RequestIDR(VENC_CHANNEL, RK_FALSE);
    if (ret != RK_SUCCESS)
    {
        log_warn("RK_MPI_VENC_RequestIDR failed: %#x", ret);
    }
}

static int32_t venc_stop()
{
    pthread_mutex_lock(&venc_mutex);
    venc_running = false;
    pthread_mutex_unlock(&venc_mutex);

    int32_t ret;
    ret = RK_MPI_VENC_StopRecvFrame(VENC_CHANNEL);
    if (ret != RK_SUCCESS)
    {
        RK_LOGE("Failed to stop receiving frames for VENC_CHANNEL, error code: %d", ret);
        return ret;
    }

    if (venc_read_thread != NULL)
    {
        pthread_join(*venc_read_thread, NULL);
        free(venc_read_thread);
        venc_read_thread = NULL;
    }

    ret = RK_MPI_VENC_DestroyChn(VENC_CHANNEL);
    if (ret != RK_SUCCESS)
    {
        RK_LOGE("Failed to destroy VENC_CHANNEL, error code: %d", ret);
        return ret;
    }

    return RK_SUCCESS;
}

struct buffer
{
    struct v4l2_plane plane_buffer;
    MB_BLK mb_blk;
};

const int input_buffer_count = 3;

// The size of one capture buffer in the pool. A frame that needs more is not
// captured: a request to the pool for a larger block does not return.
const uint32_t input_buffer_size = 1920 * 1080 * 3;

static int32_t buf_init()
{
    MB_POOL_CONFIG_S stMbPoolCfg;
    memset(&stMbPoolCfg, 0, sizeof(MB_POOL_CONFIG_S));
    stMbPoolCfg.u64MBSize = input_buffer_size;
    stMbPoolCfg.u32MBCnt = input_buffer_count;
    stMbPoolCfg.enAllocType = MB_ALLOC_TYPE_DMA;
    stMbPoolCfg.bPreAlloc = RK_TRUE;
    memPool = RK_MPI_MB_CreatePool(&stMbPoolCfg);
    if (memPool == MB_INVALID_POOLID)
    {
        return -1;
    }
    log_info("created memory pool");

    return RK_SUCCESS;
}

#define SNAPSHOT_VENC_CHANNEL 1
#define SNAPSHOT_MIN_SIZE 16
#define SNAPSHOT_JPEG_QUALITY 80
#define SNAPSHOT_FINGERPRINT_ROW_STEP 4
#define SNAPSHOT_INVERSE_SHIFT 24

typedef struct
{
    uint8_t *pixels;
    size_t capacity;
    uint32_t width;
    uint32_t height;
    VIDEO_FRAME_INFO_S frame;
} snapshot_copy_t;

static pthread_mutex_t snapshot_mutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t snapshot_encode_mutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t snapshot_cond;
static snapshot_copy_t *snapshot_copy = NULL;
static uint8_t *snapshot_pixels = NULL;
static bool snapshot_stream_active = false;
static pthread_once_t snapshot_once = PTHREAD_ONCE_INIT;
static const jetkvm_video_snapshot_request_t *snapshot_request = NULL;
static jetkvm_video_snapshot_result_t *snapshot_result = NULL;
static int snapshot_status = 0;
static bool snapshot_done = false;
static uint8_t snapshot_full_luma[256];
static uint8_t snapshot_full_chroma[256];
static uint32_t snapshot_channel_width = 0;
static uint32_t snapshot_channel_height = 0;

static void snapshot_init(void)
{
    pthread_condattr_t attr;
    pthread_condattr_init(&attr);
    pthread_condattr_setclock(&attr, CLOCK_MONOTONIC);
    pthread_cond_init(&snapshot_cond, &attr);
    pthread_condattr_destroy(&attr);

    for (int i = 0; i < 256; i++)
    {
        int luma = ((i - 16) * 255 + 109) / 219;
        int chroma = ((i - 128) * 255) / 224 + 128;
        snapshot_full_luma[i] = luma < 0 || i < 16 ? 0 : luma > 255 ? 255 : luma;
        snapshot_full_chroma[i] = chroma < 0 ? 0 : chroma > 255 ? 255 : chroma;
    }
}

static uint64_t snapshot_fingerprint(const uint8_t *src, uint32_t stride, uint32_t width, uint32_t height)
{
    uint64_t hash = 0xcbf29ce484222325ULL;
    for (uint32_t y = 0; y < height; y += SNAPSHOT_FINGERPRINT_ROW_STEP)
    {
        const uint8_t *row = src + (size_t)y * stride;
        for (uint32_t x = 0; x + 8 <= width * 2; x += 8)
        {
            uint64_t word;
            memcpy(&word, row + x, 8);
            hash = (hash ^ word) * 0x9e3779b97f4a7c15ULL;
        }
    }
    return hash;
}

static bool snapshot_scale(const uint8_t *src, uint32_t in_w, uint32_t in_h,
                           uint8_t *dst, uint32_t dst_stride, uint32_t out_w, uint32_t out_h,
                           uint32_t vir_w, uint32_t vir_h)
{
    uint32_t src_stride = in_w * 2;
    uint32_t half = in_w / 2, pairs = out_w / 2;
    uint32_t max_count = (in_w / out_w + 2) * (in_h / out_h + 1);
    size_t words = (size_t)in_w + 1 + 2 * ((size_t)half + 1) + max_count + 1;
    uint32_t *work = malloc(words * sizeof(uint32_t) + ((size_t)out_w + 1 + (size_t)in_w * 2) * sizeof(uint16_t));
    if (work == NULL)
        return false;
    uint32_t *luma = work, *cb = luma + in_w + 1, *cr = cb + half + 1, *inverse = cr + half + 1;
    uint16_t *span = (uint16_t *)(inverse + max_count + 1), *sum = span + out_w + 1;

    inverse[0] = 0;
    for (uint32_t n = 1; n <= max_count; n++)
        inverse[n] = ((1u << SNAPSHOT_INVERSE_SHIFT) + n - 1) / n;
    for (uint32_t i = 0; i <= out_w; i++)
        span[i] = (uint16_t)(i * in_w / out_w);
    luma[0] = cb[0] = cr[0] = 0;

    for (uint32_t oy = 0; oy < out_h; oy++)
    {
        uint32_t y0 = oy * in_h / out_h;
        uint32_t rows = (oy + 1) * in_h / out_h - y0;
        const uint8_t *row = src + (size_t)y0 * src_stride;
        for (uint32_t x = 0; x < src_stride; x++)
            sum[x] = row[x];
        for (uint32_t y = 1; y < rows; y++)
        {
            row += src_stride;
            for (uint32_t x = 0; x < src_stride; x++)
                sum[x] += row[x];
        }
        for (uint32_t q = 0; q < half; q++)
        {
            luma[2 * q + 1] = luma[2 * q] + sum[4 * q];
            cb[q + 1] = cb[q] + sum[4 * q + 1];
            luma[2 * q + 2] = luma[2 * q + 1] + sum[4 * q + 2];
            cr[q + 1] = cr[q] + sum[4 * q + 3];
        }

        uint8_t *out = dst + (size_t)oy * dst_stride;
        for (uint32_t p = 0; p < pairs; p++)
        {
            uint32_t xa = span[2 * p], xb = span[2 * p + 1], xc = span[2 * p + 2];
            uint32_t pa = xa / 2, pb = (xc + 1) / 2;
            uint32_t chroma = inverse[(pb - pa) * rows];
            out[0] = snapshot_full_luma[(luma[xb] - luma[xa]) * inverse[(xb - xa) * rows] >> SNAPSHOT_INVERSE_SHIFT];
            out[1] = snapshot_full_chroma[(cb[pb] - cb[pa]) * chroma >> SNAPSHOT_INVERSE_SHIFT];
            out[2] = snapshot_full_luma[(luma[xc] - luma[xb]) * inverse[(xc - xb) * rows] >> SNAPSHOT_INVERSE_SHIFT];
            out[3] = snapshot_full_chroma[(cr[pb] - cr[pa]) * chroma >> SNAPSHOT_INVERSE_SHIFT];
            out += 4;
        }
        for (uint32_t x = out_w; x < vir_w; x += 2)
        {
            memcpy(out, out - 4, 4);
            out += 4;
        }
    }
    for (uint32_t y = out_h; y < vir_h; y++)
        memcpy(dst + (size_t)y * dst_stride, dst + (size_t)(out_h - 1) * dst_stride, dst_stride);
    free(work);
    return true;
}

static void snapshot_close_channel(void)
{
    if (snapshot_channel_width == 0)
        return;
    RK_MPI_VENC_DestroyChn(SNAPSHOT_VENC_CHANNEL);
    snapshot_channel_width = 0;
    snapshot_channel_height = 0;
}

static int snapshot_encode(const jetkvm_video_snapshot_request_t *req, jetkvm_video_snapshot_result_t *res,
                           const VIDEO_FRAME_INFO_S *source, MB_BLK blk, uint32_t out_w, uint32_t out_h,
                           uint32_t vir_w, uint32_t vir_h)
{
    RK_S32 ret;
    if (snapshot_channel_width != out_w || snapshot_channel_height != out_h)
    {
        snapshot_close_channel();

        VENC_CHN_ATTR_S attr;
        memset(&attr, 0, sizeof(attr));
        attr.stVencAttr.enType = RK_VIDEO_ID_JPEG;
        attr.stVencAttr.enPixelFormat = RK_FMT_YUV422_YUYV;
        attr.stVencAttr.u32PicWidth = out_w;
        attr.stVencAttr.u32PicHeight = out_h;
        attr.stVencAttr.u32VirWidth = vir_w;
        attr.stVencAttr.u32VirHeight = vir_h;
        attr.stVencAttr.u32StreamBufCnt = 1;
        attr.stVencAttr.u32BufSize = JETKVM_VIDEO_SNAPSHOT_MAX_BYTES;
        attr.stVencAttr.enMirror = MIRROR_NONE;
        attr.stVencAttr.stAttrJpege.enReceiveMode = VENC_PIC_RECEIVE_SINGLE;

        ret = RK_MPI_VENC_CreateChn(SNAPSHOT_VENC_CHANNEL, &attr);
        if (ret != RK_SUCCESS)
        {
            log_error("snapshot: RK_MPI_VENC_CreateChn failed: %#x", ret);
            return JETKVM_VIDEO_SNAPSHOT_FAILED;
        }
        snapshot_channel_width = out_w;
        snapshot_channel_height = out_h;

        VENC_JPEG_PARAM_S jpeg;
        memset(&jpeg, 0, sizeof(jpeg));
        ret = RK_MPI_VENC_GetJpegParam(SNAPSHOT_VENC_CHANNEL, &jpeg);
        if (ret == RK_SUCCESS)
        {
            jpeg.u32Qfactor = SNAPSHOT_JPEG_QUALITY;
            ret = RK_MPI_VENC_SetJpegParam(SNAPSHOT_VENC_CHANNEL, &jpeg);
        }
        if (ret != RK_SUCCESS)
            log_warn("snapshot: setting the JPEG quality failed: %#x", ret);
    }

    int status = JETKVM_VIDEO_SNAPSHOT_FAILED;
    bool receiving = false;

    VENC_RECV_PIC_PARAM_S recv;
    memset(&recv, 0, sizeof(recv));
    recv.s32RecvPicNum = 1;
    ret = RK_MPI_VENC_StartRecvFrame(SNAPSHOT_VENC_CHANNEL, &recv);
    if (ret != RK_SUCCESS)
    {
        log_error("snapshot: RK_MPI_VENC_StartRecvFrame failed: %#x", ret);
        goto done;
    }
    receiving = true;

    VIDEO_FRAME_INFO_S frame = *source;
    frame.stVFrame.u32Width = out_w;
    frame.stVFrame.u32Height = out_h;
    frame.stVFrame.u32VirWidth = vir_w;
    frame.stVFrame.u32VirHeight = vir_h;
    frame.stVFrame.pMbBlk = blk;
    ret = RK_MPI_VENC_SendFrame(SNAPSHOT_VENC_CHANNEL, &frame, 1000);
    if (ret != RK_SUCCESS)
    {
        log_error("snapshot: RK_MPI_VENC_SendFrame failed: %#x", ret);
        goto done;
    }

    VENC_PACK_S pack;
    VENC_STREAM_S stream;
    memset(&pack, 0, sizeof(pack));
    memset(&stream, 0, sizeof(stream));
    stream.pstPack = &pack;
    ret = RK_MPI_VENC_GetStream(SNAPSHOT_VENC_CHANNEL, &stream, 1000);
    if (ret != RK_SUCCESS)
    {
        log_error("snapshot: RK_MPI_VENC_GetStream failed: %#x", ret);
        goto done;
    }
    void *data = RK_MPI_MB_Handle2VirAddr(pack.pMbBlk);
    if (data != NULL && pack.u32Len <= JETKVM_VIDEO_SNAPSHOT_MAX_BYTES)
    {
        memcpy(req->out, data, pack.u32Len);
        res->len = pack.u32Len;
        status = JETKVM_VIDEO_SNAPSHOT_OK;
    }
    else
    {
        log_error("snapshot: the JPEG of %u bytes does not fit", pack.u32Len);
    }
    RK_MPI_VENC_ReleaseStream(SNAPSHOT_VENC_CHANNEL, &stream);

done:
    if (receiving)
        RK_MPI_VENC_StopRecvFrame(SNAPSHOT_VENC_CHANNEL);
    if (status != JETKVM_VIDEO_SNAPSHOT_OK)
        snapshot_close_channel();
    return status;
}

static int snapshot_take(int fd, const VIDEO_FRAME_INFO_S *source, uint32_t width, uint32_t height)
{
    const jetkvm_video_snapshot_request_t *req = snapshot_request;
    jetkvm_video_snapshot_result_t *res = snapshot_result;
    snapshot_copy_t *copy = snapshot_copy;

    const uint8_t *src = RK_MPI_MB_Handle2VirAddr(source->stVFrame.pMbBlk);
    if (src == NULL)
        return JETKVM_VIDEO_SNAPSHOT_FAILED;
    uint32_t src_stride = (capture_stride_px >= width ? capture_stride_px : width) * 2;

    uint32_t even_width = width & ~1u;
    uint32_t crop_x = 0, crop_y = 0, crop_w = even_width, crop_h = height;
    if (req->crop_width != 0 && req->crop_height != 0)
    {
        if (req->crop_x >= width || req->crop_width > width - req->crop_x ||
            req->crop_y >= height || req->crop_height > height - req->crop_y)
            return JETKVM_VIDEO_SNAPSHOT_BAD_REGION;
        uint32_t right = (req->crop_x + req->crop_width + 1) & ~1u;
        crop_x = req->crop_x & ~1u;
        crop_y = req->crop_y;
        crop_w = (right > even_width ? even_width : right) - crop_x;
        crop_h = req->crop_height;
    }

    uint32_t out_w = crop_w, out_h = crop_h;
    if (out_w > JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH)
    {
        out_h = out_h * JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH / out_w;
        out_w = JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH;
    }
    if (out_h > JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT)
    {
        out_w = out_w * JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT / out_h;
        out_h = JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT;
    }
    out_w &= ~1u;
    out_h &= ~1u;
    if (out_w < SNAPSHOT_MIN_SIZE || out_h < SNAPSHOT_MIN_SIZE)
        return JETKVM_VIDEO_SNAPSHOT_BAD_REGION;

    size_t row_bytes = (size_t)crop_w * 2;
    if (!req->fingerprint_only && (copy == NULL || row_bytes * crop_h > copy->capacity))
        return JETKVM_VIDEO_SNAPSHOT_FAILED;

    res->len = 0;
    res->fingerprint = 0;
    res->source_width = width;
    res->source_height = height;
    res->width = out_w;
    res->height = out_h;

    struct dma_buf_sync sync = {.flags = DMA_BUF_SYNC_START | DMA_BUF_SYNC_READ};
    ioctl(fd, DMA_BUF_IOCTL_SYNC, &sync);

    if (req->fingerprint_only)
    {
        res->fingerprint = snapshot_fingerprint(src, src_stride, width, height);
    }
    else
    {
        const uint8_t *row = src + (size_t)crop_y * src_stride + (size_t)crop_x * 2;
        uint8_t *out = copy->pixels;
        for (uint32_t y = 0; y < crop_h; y++, row += src_stride, out += row_bytes)
            memcpy(out, row, row_bytes);
        copy->width = crop_w;
        copy->height = crop_h;
        copy->frame = *source;
    }

    sync.flags = DMA_BUF_SYNC_END | DMA_BUF_SYNC_READ;
    ioctl(fd, DMA_BUF_IOCTL_SYNC, &sync);
    return JETKVM_VIDEO_SNAPSHOT_OK;
}

static int snapshot_finish(const jetkvm_video_snapshot_request_t *req, jetkvm_video_snapshot_result_t *res,
                           const snapshot_copy_t *copy)
{
    uint32_t out_w = res->width, out_h = res->height;
    uint32_t vir_w = RK_ALIGN_16(out_w), vir_h = RK_ALIGN_16(out_h);

    int status = JETKVM_VIDEO_SNAPSHOT_FAILED;
    MB_BLK blk = RK_NULL;
    if (RK_MPI_SYS_MmzAlloc_Cached(&blk, RK_NULL, RK_NULL, vir_w * 2 * vir_h) != RK_SUCCESS)
    {
        log_error("snapshot: no memory for a %ux%u frame", vir_w, vir_h);
        return status;
    }
    if (snapshot_scale(copy->pixels, copy->width, copy->height, RK_MPI_MB_Handle2VirAddr(blk), vir_w * 2, out_w, out_h, vir_w, vir_h))
    {
        RK_MPI_SYS_MmzFlushCache(blk, RK_FALSE);
        status = snapshot_encode(req, res, &copy->frame, blk, out_w, out_h, vir_w, vir_h);
    }
    else
    {
        log_error("snapshot: no memory to scale a %ux%u frame", copy->width, copy->height);
    }
    RK_MPI_SYS_Free(blk);
    if (!snapshot_stream_active)
        snapshot_close_channel();
    return status;
}

static void snapshot_serve(int fd, const VIDEO_FRAME_INFO_S *source, uint32_t width, uint32_t height)
{
    pthread_mutex_lock(&snapshot_mutex);
    if (snapshot_request != NULL && !snapshot_done)
    {
        snapshot_status = snapshot_take(fd, source, width, height);
        snapshot_done = true;
        pthread_cond_signal(&snapshot_cond);
    }
    pthread_mutex_unlock(&snapshot_mutex);
}

int video_snapshot(const jetkvm_video_snapshot_request_t *request, jetkvm_video_snapshot_result_t *result)
{
    pthread_once(&snapshot_once, snapshot_init);

    snapshot_copy_t copy;
    memset(&copy, 0, sizeof(copy));
    if (!request->fingerprint_only)
    {
        if (snapshot_pixels == NULL)
        {
            snapshot_pixels = malloc(input_buffer_size);
            if (snapshot_pixels == NULL)
            {
                log_error("snapshot: no memory for a copy of %u bytes", input_buffer_size);
                return JETKVM_VIDEO_SNAPSHOT_FAILED;
            }
            memset(snapshot_pixels, 0, input_buffer_size);
        }
        copy.pixels = snapshot_pixels;
        copy.capacity = input_buffer_size;
    }

    struct timespec deadline;
    clock_gettime(CLOCK_MONOTONIC, &deadline);
    deadline.tv_sec += request->timeout_ms / 1000;
    deadline.tv_nsec += (long)(request->timeout_ms % 1000) * 1000000L;
    if (deadline.tv_nsec >= 1000000000L)
    {
        deadline.tv_sec++;
        deadline.tv_nsec -= 1000000000L;
    }

    pthread_mutex_lock(&snapshot_mutex);
    snapshot_request = request;
    snapshot_result = result;
    snapshot_copy = copy.pixels != NULL ? &copy : NULL;
    snapshot_done = false;
    int rc = 0;
    while (!snapshot_done && rc == 0)
    {
        rc = pthread_cond_timedwait(&snapshot_cond, &snapshot_mutex, &deadline);
    }
    int status = snapshot_done ? snapshot_status : JETKVM_VIDEO_SNAPSHOT_NO_FRAME;
    snapshot_request = NULL;
    snapshot_result = NULL;
    snapshot_copy = NULL;
    pthread_mutex_unlock(&snapshot_mutex);

    if (status == JETKVM_VIDEO_SNAPSHOT_OK && !request->fingerprint_only)
    {
        pthread_mutex_lock(&snapshot_encode_mutex);
        status = snapshot_finish(request, result, &copy);
        pthread_mutex_unlock(&snapshot_encode_mutex);
    }
    return status;
}

#define JPEG_STREAM_VENC_CHANNEL 2
#define JPEG_STREAM_CHANGE_MARGIN 8
#define JPEG_STREAM_REFRESH_US 1000000
#define JPEG_STREAM_PACING_SLACK_US 4000
#define JPEG_STREAM_STUCK_US 1000000
#define JPEG_STREAM_RETRY_US 1000000
#define JPEG_STREAM_MIN_FPS 1
#define JPEG_STREAM_MAX_FPS 60
#define JPEG_STREAM_MIN_QUALITY 10
#define JPEG_STREAM_MAX_QUALITY 95
#define JPEG_LUMA_RANGE 219
#define JPEG_CHROMA_RANGE 224

static const uint8_t jpeg_base_luma[64] = {
    16, 11, 10, 16, 24, 40, 51, 61,
    12, 12, 14, 19, 26, 58, 60, 55,
    14, 13, 16, 24, 40, 57, 69, 56,
    14, 17, 22, 29, 51, 87, 80, 62,
    18, 22, 37, 56, 68, 109, 103, 77,
    24, 35, 55, 64, 81, 104, 113, 92,
    49, 64, 78, 87, 103, 121, 120, 101,
    72, 92, 95, 98, 112, 100, 103, 99};

static const uint8_t jpeg_base_chroma[64] = {
    17, 18, 24, 47, 99, 99, 99, 99,
    18, 21, 26, 66, 99, 99, 99, 99,
    24, 26, 56, 99, 99, 99, 99, 99,
    47, 66, 99, 99, 99, 99, 99, 99,
    99, 99, 99, 99, 99, 99, 99, 99,
    99, 99, 99, 99, 99, 99, 99, 99,
    99, 99, 99, 99, 99, 99, 99, 99,
    99, 99, 99, 99, 99, 99, 99, 99};

static pthread_mutex_t jpeg_stream_mutex = PTHREAD_MUTEX_INITIALIZER;
static bool jpeg_stream_wanted = false;
static uint32_t jpeg_stream_wanted_fps = 0;
static uint32_t jpeg_stream_wanted_quality = 0;

static bool jpeg_stream_open = false;
static uint32_t jpeg_stream_quality = 0;
static uint32_t jpeg_stream_width = 0;
static uint32_t jpeg_stream_height = 0;
static uint64_t jpeg_stream_sent_us = 0;
static uint64_t jpeg_stream_next_us = 0;
static uint32_t jpeg_stream_paced_fps = 0;
static uint64_t jpeg_stream_retry_us = 0;
static uint64_t jpeg_stream_quality_retry_us = 0;
static pthread_t jpeg_stream_thread;
static atomic_bool jpeg_stream_running = false;
static atomic_bool jpeg_stream_dirty = false;
static atomic_int jpeg_stream_inflight = 0;

static uint32_t jpeg_full_range(uint32_t value, uint32_t range)
{
    uint32_t full = (value * 255 + range / 2) / range;
    return full > 255 ? 255 : full;
}

static uint8_t jpeg_range_step(uint32_t value, uint32_t range)
{
    for (; value < range; value++)
    {
        int32_t error = (int32_t)(jpeg_full_range(value, range) * range) - (int32_t)(value * 255);
        if (error < 0)
            error = -error;
        if ((uint32_t)error * 64 <= value * 255)
            break;
    }
    return value > range ? range : value;
}

static void jpeg_quantization_table(uint8_t *table, const uint8_t *base, uint32_t quality, uint32_t range)
{
    uint32_t scale = quality < 50 ? 5000 / quality : 200 - quality * 2;
    for (int i = 0; i < 64; i++)
    {
        uint32_t value = (base[i] * scale + 50) / 100;
        table[i] = jpeg_range_step(value < 1 ? 1 : value, range);
    }
}

static void jpeg_expand_range(uint8_t *jpeg, uint32_t len)
{
    uint32_t pos = 2;
    while (pos + 4 <= len && jpeg[pos] == 0xFF && jpeg[pos + 1] != 0xDA)
    {
        uint32_t segment = ((uint32_t)jpeg[pos + 2] << 8) | jpeg[pos + 3];
        uint32_t end = pos + 2 + segment;
        if (segment < 2 || end > len)
            return;
        if (jpeg[pos + 1] == 0xDB)
        {
            uint32_t p = pos + 4;
            while (p + 65 <= end && (jpeg[p] >> 4) == 0)
            {
                uint32_t range = (jpeg[p] & 0x0F) == 0 ? JPEG_LUMA_RANGE : JPEG_CHROMA_RANGE;
                for (uint32_t i = 1; i <= 64; i++)
                    jpeg[p + i] = jpeg_full_range(jpeg[p + i], range);
                p += 65;
            }
        }
        pos = end;
    }
}

static void *jpeg_stream_read(void *arg)
{
    (void)arg;
    VENC_PACK_S pack;
    VENC_STREAM_S stream;
    while (jpeg_stream_running)
    {
        memset(&pack, 0, sizeof(pack));
        memset(&stream, 0, sizeof(stream));
        stream.pstPack = &pack;
        RK_S32 ret = RK_MPI_VENC_GetStream(JPEG_STREAM_VENC_CHANNEL, &stream, 200);
        if (ret == RK_ERR_VENC_BUF_EMPTY)
            continue;
        if (ret != RK_SUCCESS)
        {
            log_error("jpeg stream: RK_MPI_VENC_GetStream failed: %#x", ret);
            atomic_store(&jpeg_stream_inflight, 0);
            usleep(100000);
            continue;
        }
        uint8_t *data = RK_MPI_MB_Handle2VirAddr(pack.pMbBlk);
        if (data != NULL && pack.u32Len > 4)
        {
            jpeg_expand_range(data, pack.u32Len);
            if (video_ring_active())
            {
                video_ring_send_jpeg(data, (size_t)pack.u32Len, pack.u64PTS,
                                     (uint16_t)jpeg_stream_width, (uint16_t)jpeg_stream_height);
            }
            else
            {
                video_send_jpeg(data, (ssize_t)pack.u32Len, pack.u64PTS);
            }
        }
        RK_MPI_VENC_ReleaseStream(JPEG_STREAM_VENC_CHANNEL, &stream);
        int prev = atomic_fetch_sub(&jpeg_stream_inflight, 1);
        if (prev <= 0)
            atomic_store(&jpeg_stream_inflight, 0);
    }
    return NULL;
}

static void jpeg_stream_close(void)
{
    if (!jpeg_stream_open)
        return;
    jpeg_stream_running = false;
    pthread_join(jpeg_stream_thread, NULL);
    RK_MPI_VENC_StopRecvFrame(JPEG_STREAM_VENC_CHANNEL);
    RK_MPI_VENC_DestroyChn(JPEG_STREAM_VENC_CHANNEL);
    jpeg_stream_open = false;
    atomic_store(&jpeg_stream_inflight, 0);
    jpeg_stream_next_us = 0;
    log_info("jpeg stream: closed");
}

static bool jpeg_stream_set_quality(uint32_t quality)
{
    VENC_JPEG_PARAM_S jpeg;
    memset(&jpeg, 0, sizeof(jpeg));
    RK_S32 ret = RK_MPI_VENC_GetJpegParam(JPEG_STREAM_VENC_CHANNEL, &jpeg);
    if (ret == RK_SUCCESS)
    {
        jpeg.u32Qfactor = 0;
        jpeg_quantization_table(jpeg.u8YQt, jpeg_base_luma, quality, JPEG_LUMA_RANGE);
        jpeg_quantization_table(jpeg.u8CbQt, jpeg_base_chroma, quality, JPEG_CHROMA_RANGE);
        memcpy(jpeg.u8CrQt, jpeg.u8CbQt, sizeof(jpeg.u8CrQt));
        ret = RK_MPI_VENC_SetJpegParam(JPEG_STREAM_VENC_CHANNEL, &jpeg);
    }
    if (ret != RK_SUCCESS)
    {
        log_warn("jpeg stream: setting the quantization tables failed: %#x", ret);
        return false;
    }
    jpeg_stream_quality = quality;
    return true;
}

static bool jpeg_stream_start(uint32_t width, uint32_t height, uint32_t quality)
{
    VENC_CHN_ATTR_S attr;
    memset(&attr, 0, sizeof(attr));
    attr.stVencAttr.enType = RK_VIDEO_ID_JPEG;
    attr.stVencAttr.enPixelFormat = RK_FMT_YUV422_YUYV;
    attr.stVencAttr.u32PicWidth = width;
    attr.stVencAttr.u32PicHeight = height;
    attr.stVencAttr.u32VirWidth = venc_vir_width(width);
    attr.stVencAttr.u32VirHeight = RK_ALIGN_16(height);
    attr.stVencAttr.u32StreamBufCnt = 2;
    attr.stVencAttr.u32BufSize = JETKVM_VIDEO_JPEG_MAX_BYTES;
    attr.stVencAttr.enMirror = MIRROR_NONE;
    attr.stVencAttr.stAttrJpege.enReceiveMode = VENC_PIC_RECEIVE_MULTI;

    RK_S32 ret = RK_MPI_VENC_CreateChn(JPEG_STREAM_VENC_CHANNEL, &attr);
    if (ret != RK_SUCCESS)
    {
        log_error("jpeg stream: RK_MPI_VENC_CreateChn failed: %#x", ret);
        return false;
    }

    jpeg_stream_quality = 0;
    jpeg_stream_quality_retry_us = 0;
    jpeg_stream_set_quality(quality);

    VENC_RECV_PIC_PARAM_S recv;
    memset(&recv, 0, sizeof(recv));
    recv.s32RecvPicNum = -1;
    ret = RK_MPI_VENC_StartRecvFrame(JPEG_STREAM_VENC_CHANNEL, &recv);
    if (ret != RK_SUCCESS)
    {
        log_error("jpeg stream: RK_MPI_VENC_StartRecvFrame failed: %#x", ret);
        RK_MPI_VENC_DestroyChn(JPEG_STREAM_VENC_CHANNEL);
        return false;
    }

    jpeg_stream_open = true;
    jpeg_stream_width = width;
    jpeg_stream_height = height;
    jpeg_stream_sent_us = 0;
    jpeg_stream_next_us = 0;
    atomic_store(&jpeg_stream_inflight, 0);
    jpeg_stream_dirty = true;

    jpeg_stream_running = true;
    if (pthread_create(&jpeg_stream_thread, NULL, jpeg_stream_read, NULL) != 0)
    {
        log_error("jpeg stream: failed to start the reader thread");
        jpeg_stream_running = false;
        jpeg_stream_open = false;
        RK_MPI_VENC_StopRecvFrame(JPEG_STREAM_VENC_CHANNEL);
        RK_MPI_VENC_DestroyChn(JPEG_STREAM_VENC_CHANNEL);
        return false;
    }
    log_info("jpeg stream: started at %ux%u, quality %u", width, height, quality);
    return true;
}

static void jpeg_stream_serve(const VIDEO_FRAME_INFO_S *frame, uint32_t width, uint32_t height)
{
    pthread_mutex_lock(&jpeg_stream_mutex);
    bool wanted = jpeg_stream_wanted;
    uint32_t fps = jpeg_stream_wanted_fps;
    uint32_t quality = jpeg_stream_wanted_quality;
    pthread_mutex_unlock(&jpeg_stream_mutex);

    if (jpeg_stream_open && (!wanted || width != jpeg_stream_width || height != jpeg_stream_height))
        jpeg_stream_close();
    if (!wanted)
        return;

    uint64_t now = frame->stVFrame.u64PTS;
    if (!jpeg_stream_open)
    {
        if (now < jpeg_stream_retry_us)
            return;
        if (!jpeg_stream_start(width, height, quality))
        {
            jpeg_stream_retry_us = now + JPEG_STREAM_RETRY_US;
            return;
        }
    }
    int inflight = atomic_load(&jpeg_stream_inflight);
    if (inflight >= 2)
    {
        if (now - jpeg_stream_sent_us < JPEG_STREAM_STUCK_US)
            return;
        log_warn("jpeg stream: no picture from the encoder for %llu ms", (now - jpeg_stream_sent_us) / 1000);
        atomic_store(&jpeg_stream_inflight, 0);
        jpeg_stream_dirty = true;
    }
    if (quality != jpeg_stream_quality && now >= jpeg_stream_quality_retry_us)
    {
        if (jpeg_stream_set_quality(quality))
            jpeg_stream_dirty = true;
        else
            jpeg_stream_quality_retry_us = now + JPEG_STREAM_RETRY_US;
    }
    if (now - jpeg_stream_sent_us >= JPEG_STREAM_REFRESH_US)
        jpeg_stream_dirty = true;
    if (!jpeg_stream_dirty)
        return;

    uint64_t interval_us = 1000000u / fps;
    // A deadline from another rate is of no use: after 4 fps it can be 250 ms away.
    if (fps != jpeg_stream_paced_fps || jpeg_stream_next_us == 0 || now > jpeg_stream_next_us + interval_us * 2)
        jpeg_stream_next_us = now;
    jpeg_stream_paced_fps = fps;
    if (now + JPEG_STREAM_PACING_SLACK_US < jpeg_stream_next_us)
        return;

    jpeg_stream_dirty = false;
    atomic_fetch_add(&jpeg_stream_inflight, 1);
    jpeg_stream_sent_us = now;
    jpeg_stream_next_us += interval_us;
    RK_S32 ret = RK_MPI_VENC_SendFrame(JPEG_STREAM_VENC_CHANNEL, frame, 0);
    if (ret != RK_SUCCESS)
    {
        int prev = atomic_fetch_sub(&jpeg_stream_inflight, 1);
        if (prev <= 0)
            atomic_store(&jpeg_stream_inflight, 0);
        jpeg_stream_dirty = true;
    }
}

void video_set_jpeg_stream(bool enabled, uint32_t fps, uint32_t quality)
{
    if (fps < JPEG_STREAM_MIN_FPS)
        fps = JPEG_STREAM_MIN_FPS;
    if (fps > JPEG_STREAM_MAX_FPS)
        fps = JPEG_STREAM_MAX_FPS;
    if (quality < JPEG_STREAM_MIN_QUALITY)
        quality = JPEG_STREAM_MIN_QUALITY;
    if (quality > JPEG_STREAM_MAX_QUALITY)
        quality = JPEG_STREAM_MAX_QUALITY;

    pthread_mutex_lock(&jpeg_stream_mutex);
    if (enabled && !jpeg_stream_wanted)
        jpeg_stream_dirty = true;
    jpeg_stream_wanted = enabled;
    jpeg_stream_wanted_fps = fps;
    jpeg_stream_wanted_quality = quality;
    pthread_mutex_unlock(&jpeg_stream_mutex);
}

pthread_t *format_thread = NULL;

int video_init(float factor)
{
    stop_event_fd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
    stall_event_fd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
    if (stop_event_fd < 0 || stall_event_fd < 0)
    {
        log_error("failed to create the video events: %s", strerror(errno));
        return errno;
    }
    detect_sleep_mode();

    if (factor <= 0) {
        factor = 1.0f;
    }
    quality_factor = factor;

    if (RK_MPI_SYS_Init() != RK_SUCCESS)
    {
        log_error("RK_MPI_SYS_Init failed");
        return RK_FAILURE;
    }

    if (sub_dev_fd < 0)
    {
        sub_dev_fd = open(SUB_DEV, O_RDWR);
        if (sub_dev_fd < 0)
        {
            log_error("failed to open control sub device %s: %s", SUB_DEV, strerror(errno));
            return errno;
        }
        log_info("opened control sub device %s", SUB_DEV);
    }

    int32_t ret = buf_init();
    if (ret != RK_SUCCESS)
    {
        log_error("buf_init failed with error: %d", ret);
        return ret;
    }
    log_info("buf_init completed successfully");

    format_thread = malloc(sizeof(pthread_t));
    pthread_create(format_thread, NULL, run_detect_format, NULL);
    return RK_SUCCESS;
}

// static int32_t venc_set_param(int32_t bitrate, int32_t max_bitrate, int32_t width, int32_t height)
// {

//     VENC_CHN_ATTR_S stAttr;
//     populate_venc_attr(&stAttr, bitrate, max_bitrate, width, height);
//     VENC_CHN_PARAM_S stParam;
//     memset(&stParam, 0, sizeof(VENC_CHN_PARAM_S));

//     RK_MPI_VENC_StopRecvFrame(VENC_CHANNEL);

//     int32_t ret = RK_MPI_VENC_SetChnParam(VENC_CHANNEL, &stAttr);
//     if (ret < 0)
//     {
//         RK_LOGE("error RK_MPI_VENC_SetChnParam, %d", ret);
//         return ret;
//     }
//     VENC_RECV_PIC_PARAM_S stRecvParam;
//     memset(&stRecvParam, 0, sizeof(VENC_RECV_PIC_PARAM_S));
//     stRecvParam.s32RecvPicNum = -1;
//     ret = RK_MPI_VENC_StartRecvFrame(VENC_CHANNEL, &stRecvParam);
//     if (ret < 0)
//     {
//         RK_LOGE("error RK_MPI_VENC_StartRecvFrame, %d", ret);
//         return ret;
//     }

//     return RK_SUCCESS;
// }

/**
 * @brief Continuously reads encoded video streams and sends them over unix socket.
 *
 * @param arg Unused parameter (void pointer for thread compatibility)
 * @return NULL Always returns NULL
 */
static void *venc_read_stream(void *arg)
{
    (void)arg;
    void *pData = RK_NULL;
    int loopCount = 0;
    int s32Ret;

    set_realtime_priority("encoder output");
    min_window_t encode_times = {0};
    VENC_STREAM_S stFrame;
    stFrame.pstPack = malloc(sizeof(VENC_PACK_S));
    RK_U32 still_bytes = UINT32_MAX;
    while (venc_running)
    {
        log_trace("RK_MPI_VENC_GetStream");
        s32Ret = RK_MPI_VENC_GetStream(VENC_CHANNEL, &stFrame, 200); // blocks max 200ms
        if (s32Ret == RK_SUCCESS)
        {
            RK_U64 nowUs = get_us();
            RK_U64 sentUs = encode_sent_at(stFrame.pstPack->u64PTS);
            if (sentUs != 0)
            {
                min_window_add(&encode_times, nowUs - sentUs);
                if (encode_times.count >= ENCODE_LEAD_SETTLE_FRAMES)
                    atomic_store(&encode_min_us, min_window_get(&encode_times));
            }
            log_trace("chn:0, loopCount:%d enc->seq:%d wd:%d pts=%llu delay=%lldus",
                   loopCount, stFrame.u32Seq, stFrame.pstPack->u32Len,
                   stFrame.pstPack->u64PTS, nowUs - stFrame.pstPack->u64PTS);
            pData = RK_MPI_MB_Handle2VirAddr(stFrame.pstPack->pMbBlk);
            if (video_ring_active())
            {
                video_ring_send_video(pData, (size_t)stFrame.pstPack->u32Len, stFrame.pstPack->u64PTS,
                                      venc_codec_type, (uint16_t)venc_width, (uint16_t)venc_height);
            }
            else
            {
                video_send_frame(pData, (ssize_t)stFrame.pstPack->u32Len, stFrame.pstPack->u64PTS, venc_codec_type);
            }
            RK_U32 bytes = stFrame.pstPack->u32Len;
            if (bytes < still_bytes)
                still_bytes = bytes;
            if (bytes > still_bytes + still_bytes / 8 + JPEG_STREAM_CHANGE_MARGIN)
                jpeg_stream_dirty = true;
            s32Ret = RK_MPI_VENC_ReleaseStream(VENC_CHANNEL, &stFrame);
            if (s32Ret != RK_SUCCESS)
            {
                log_error("RK_MPI_VENC_ReleaseStream fail %x", s32Ret);
            }
            loopCount++;
        }
        else
        {
            if (s32Ret == RK_ERR_VENC_BUF_EMPTY)
            {
                continue;
            }
            log_error("RK_MPI_VENC_GetStream fail %x", s32Ret);
            break;
        }
    }
    log_info("exiting venc_read_stream");
    free(stFrame.pstPack);
    return NULL;
}

uint32_t detected_width, detected_height;
// detected_fps is the rounded source vrefresh from the latest dv-timings query.
// 60 is a safe default until the first SOURCE_CHANGE event fires.
uint32_t detected_fps = 60;
bool detected_signal = false, streaming_flag = false;

bool streaming_stopped = true;
pthread_mutex_t streaming_stopped_mutex = PTHREAD_MUTEX_INITIALIZER;

pthread_t *streaming_thread = NULL;
pthread_mutex_t streaming_mutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t video_lifecycle_mutex = PTHREAD_MUTEX_INITIALIZER;

bool get_streaming_flag()
{
    log_info("getting streaming flag");
    pthread_mutex_lock(&streaming_mutex);
    bool flag = streaming_flag;
    pthread_mutex_unlock(&streaming_mutex);
    return flag;
}

void set_streaming_flag(bool flag)
{
    log_info("setting streaming flag to %d", flag);

    pthread_mutex_lock(&streaming_mutex);
    streaming_flag = flag;
    eventfd_t ignored;
    if (flag)
        eventfd_read(stop_event_fd, &ignored);
    else
        eventfd_write(stop_event_fd, 1);
    pthread_mutex_unlock(&streaming_mutex);

    video_send_format_report();
}

void set_streaming_stopped(bool stopped)
{
    pthread_mutex_lock(&streaming_stopped_mutex);
    streaming_stopped = stopped;
    pthread_mutex_unlock(&streaming_stopped_mutex);

    video_send_format_report();
}

bool get_streaming_stopped()
{
    pthread_mutex_lock(&streaming_stopped_mutex);
    bool stopped = streaming_stopped;
    pthread_mutex_unlock(&streaming_stopped_mutex);
    return stopped;
}

void write_buffer_to_file(const uint8_t *buffer, size_t length, const char *filename)
{
    FILE *file = fopen(filename, "wb");
    fwrite(buffer, 1, length, file);
    fclose(file);
}

static void *run_video_stream_body(void *arg);

// release_capture_buffers gives back the memory blocks a capture setup took.
// The pool holds only input_buffer_count blocks, so a setup that fails without
// it leaves every later start unable to get them.
static void release_capture_buffers(struct buffer *buffers)
{
    for (int i = 0; i < input_buffer_count; i++)
    {
        if (buffers[i].mb_blk != NULL)
        {
            RK_MPI_MB_ReleaseMB(buffers[i].mb_blk);
            buffers[i].mb_blk = NULL;
        }
    }
}

// run_video_stream marks the stream stopped on every exit of its body, the
// early error returns included, so a later start can reap the thread.
void *run_video_stream(void *arg)
{
    void *result = run_video_stream_body(arg);
    set_streaming_stopped(true);
    return result;
}

static void *run_video_stream_body(void *arg)
{
    enum v4l2_buf_type type = V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE;

    log_info("running video stream");

    set_streaming_stopped(false);
    unsigned waits_without_signal = 0;
    while (streaming_flag)
    {
        if (detected_signal == false)
        {
            usleep(10000); // Reduced to 10ms for better responsiveness to streaming_flag changes
            if (waits_without_signal++ % 10 == 0)
                eventfd_write(stall_event_fd, 1);
            continue;
        }

        int video_dev_fd = open(VIDEO_DEV, O_RDWR);
        if (video_dev_fd < 0)
        {
            log_error("failed to open video capture device %s: %s", VIDEO_DEV, strerror(errno));
            usleep(1000000);
            continue;
        }
        log_info("opened video capture device %s", VIDEO_DEV);

        uint32_t width = detected_width;
        uint32_t height = detected_height;
        uint32_t fps = detected_fps;
        struct v4l2_format fmt;
        memset(&fmt, 0, sizeof(struct v4l2_format));
        fmt.type = type;
        fmt.fmt.pix_mp.width = width;
        fmt.fmt.pix_mp.height = height;
        fmt.fmt.pix_mp.pixelformat = V4L2_PIX_FMT_YUYV;
        fmt.fmt.pix_mp.field = V4L2_FIELD_ANY;
        set_v4l2_yuv_colorimetry(&fmt.fmt.pix_mp, height);

        if (ioctl(video_dev_fd, VIDIOC_S_FMT, &fmt) < 0)
        {
            log_error("Set format fail: %s", strerror(errno));
            usleep(100000); // Sleep for 100 milliseconds
            close(video_dev_fd);
            continue;
        }
        capture_stride_px = fmt.fmt.pix_mp.plane_fmt[0].bytesperline / 2;
        log_info("capture stride: %u bytes per line, %u px", fmt.fmt.pix_mp.plane_fmt[0].bytesperline, capture_stride_px);
        if (capture_stride_px % 8 != 0)
            log_warn("capture stride of %u px is not encoder aligned; this width will shear", capture_stride_px);
        log_info("capture colorimetry: colorspace=%u ycbcr_enc=%u quantization=%u xfer=%u",
                 fmt.fmt.pix_mp.colorspace, fmt.fmt.pix_mp.ycbcr_enc,
                 fmt.fmt.pix_mp.quantization, fmt.fmt.pix_mp.xfer_func);

        if (fmt.fmt.pix_mp.plane_fmt[0].sizeimage > input_buffer_size)
        {
            log_error("a %ux%u frame of %u bytes does not fit a capture buffer of %u bytes",
                      width, height, fmt.fmt.pix_mp.plane_fmt[0].sizeimage, input_buffer_size);
            close(video_dev_fd);
            usleep(1000000);
            continue;
        }

        struct v4l2_buffer buf;

        struct v4l2_requestbuffers req;
        req.count = input_buffer_count;
        req.type = V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE;
        req.memory = V4L2_MEMORY_DMABUF;

        if (ioctl(video_dev_fd, VIDIOC_REQBUFS, &req) < 0)
        {
            log_error("VIDIOC_REQBUFS failed: %s", strerror(errno));
            close(video_dev_fd);
            return (void *)errno;
        }
        log_info("VIDIOC_REQBUFS successful");

        struct buffer buffers[3] = {};
        log_info("allocated buffers");

        for (int i = 0; i < input_buffer_count; i++)
        {
            struct v4l2_plane *planes_buffer = &buffers[i].plane_buffer;
            memset(planes_buffer, 0, sizeof(struct v4l2_plane));

            memset(&buf, 0, sizeof(buf));
            buf.type = V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE;
            buf.memory = V4L2_MEMORY_DMABUF;
            buf.m.planes = planes_buffer;
            buf.length = 1;
            buf.index = i;

            if (-1 == ioctl(video_dev_fd, VIDIOC_QUERYBUF, &buf))
            {
                log_error("VIDIOC_QUERYBUF failed: %s", strerror(errno));
                req.count = i;
                release_capture_buffers(buffers);
                close(video_dev_fd);
                return (void *)errno;
            }
            log_info("VIDIOC_QUERYBUF successful for buffer %d", i);

            log_info("plane: length = %d", planes_buffer->length);
            log_info("plane: offset = %d", planes_buffer->m.mem_offset);

            MB_BLK blk = RK_MPI_MB_GetMB(memPool, (planes_buffer)->length, RK_TRUE);
            if (blk == NULL)
            {
                log_error("get mb blk failed!");
                release_capture_buffers(buffers);
                close(video_dev_fd);
                return (void *)errno;
            }
            log_info("Got memory block for buffer %d", i);

            buffers[i].mb_blk = blk;

            RK_S32 buf_fd = (RK_MPI_MB_Handle2Fd(blk));
            if (buf_fd < 0)
            {
                log_error("RK_MPI_MB_Handle2Fd failed!");
                release_capture_buffers(buffers);
                close(video_dev_fd);
                return (void *)errno;
            }
            log_info("Converted memory block to file descriptor for buffer %d", i);
            planes_buffer->m.fd = buf_fd;
        }

        for (int i = 0; i < input_buffer_count; ++i)
        {
            struct v4l2_buffer buf;
            memset(&buf, 0, sizeof(buf));
            buf.type = V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE;
            buf.memory = V4L2_MEMORY_DMABUF;
            buf.length = 1;
            buf.index = i;
            buf.m.planes = &buffers[i].plane_buffer;
            if (ioctl(video_dev_fd, VIDIOC_QBUF, &buf) < 0)
            {
                log_error("VIDIOC_QBUF failed: %s", strerror(errno));
                release_capture_buffers(buffers);
                close(video_dev_fd);
                return (void *)errno;
            }
            log_info("VIDIOC_QBUF successful for buffer %d", i);
        }

        if (ioctl(video_dev_fd, VIDIOC_STREAMON, &type) < 0)
        {
            log_error("VIDIOC_STREAMON failed: %s", strerror(errno));
            release_capture_buffers(buffers);
            close(video_dev_fd);
            return (void *)errno;
        }

        struct v4l2_plane tmp_plane;

        // Set VENC parameters
        int32_t bitrate = calculate_bitrate(quality_factor, width, height);
        RK_S32 ret = venc_start(bitrate, bitrate * 3 / 2, width, height, fps);
        if (ret != RK_SUCCESS)
        {
            log_error("Set VENC parameters failed with %#x", ret);
            goto cleanup;
        }
        pthread_mutex_lock(&snapshot_encode_mutex);
        snapshot_stream_active = true;
        pthread_mutex_unlock(&snapshot_encode_mutex);

        fd_set fds;
        struct timeval tv;
        int r;
        uint32_t num = 0;
        VIDEO_FRAME_INFO_S stFrame;
        memset(&stFrame, 0, sizeof(VIDEO_FRAME_INFO_S));
        stFrame.stVFrame.u32Width = width;
        stFrame.stVFrame.u32Height = height;
        stFrame.stVFrame.u32VirWidth = venc_vir_width(width);
        stFrame.stVFrame.u32VirHeight = RK_ALIGN_16(height);
        stFrame.stVFrame.enField = VIDEO_FIELD_FRAME;
        stFrame.stVFrame.enPixelFormat = RK_FMT_YUV422_YUYV;
        stFrame.stVFrame.enVideoFormat = VIDEO_FORMAT_LINEAR;
        stFrame.stVFrame.enCompressMode = COMPRESS_MODE_NONE;
        stFrame.stVFrame.enDynamicRange = DYNAMIC_RANGE_SDR8;
        stFrame.stVFrame.enColorGamut = color_gamut_for_height(height);

        set_realtime_priority("capture");
        frame_clock_t frame_clock = {0};
        uint32_t next_index = 0;
        bool encoding_next = false;
        int stalled_waits = 0;
        RK_U64 last_pts = 0;

        while (streaming_flag)
        {
            RK_U64 encode_at;
            bool can_lead = !encoding_next && frame_clock_next_encode(&frame_clock, &encode_at);
            RK_U64 wait_us = STALL_US;
            if (can_lead)
            {
                RK_U64 now = get_us();
                wait_us = encode_at > now ? encode_at - now : 0;
            }

            FD_ZERO(&fds);
            FD_SET(video_dev_fd, &fds);
            FD_SET(stop_event_fd, &fds);
            tv.tv_sec = wait_us / 1000000;
            tv.tv_usec = wait_us % 1000000;

            r = select((video_dev_fd > stop_event_fd ? video_dev_fd : stop_event_fd) + 1, &fds, NULL, NULL, &tv);
            if (r == 0 && can_lead)
            {
                RK_U64 pts = frame_clock.start_us + frame_clock.period_us;
                if (pts <= last_pts)
                    pts = last_pts + 1;
                if (send_frame(&stFrame, buffers[next_index].mb_blk, pts, num) == RK_SUCCESS)
                {
                    last_pts = pts;
                    num++;
                    encoding_next = true;
                }
                else
                {
                    frame_clock.settled = 0;
                }
                continue;
            }
            if (r == 0 && ++stalled_waits < 1000000 / STALL_US)
            {
                eventfd_write(stall_event_fd, 1);
                continue;
            }
            if (r == 0)
            {
                log_info("select timeout");
                ensure_sleep_mode_disabled();
                break;
            }
            if (r == -1)
            {
                if (errno == EINTR)
                {
                    continue;
                }
                log_error("select in video streaming");
                break;
            }
            if (!FD_ISSET(video_dev_fd, &fds))
                continue;
            memset(&buf, 0, sizeof(buf));
            buf.type = V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE;
            buf.memory = V4L2_MEMORY_DMABUF;
            buf.m.planes = &tmp_plane;
            buf.length = 1;
            if (ioctl(video_dev_fd, VIDIOC_DQBUF, &buf) < 0)
            {
                log_error("VIDIOC_DQBUF failed: %s", strerror(errno));
                break;
            }
            log_trace("got frame, bytesused = %d", tmp_plane.bytesused);
            stalled_waits = 0;
            RK_U64 done_us = get_us();
            RK_U64 start_us = (RK_U64)buf.timestamp.tv_sec * 1000000 + buf.timestamp.tv_usec;
            bool encoded = encoding_next && buf.index == next_index && buf.sequence == frame_clock.last_sequence + 1;
            encoding_next = false;
            next_index = (buf.index + 1) % input_buffer_count;
            bool was_settled = frame_clock.settled > 0;
            frame_clock_update(&frame_clock, start_us, done_us, buf.sequence);
            if (was_settled && frame_clock.settled == 0)
                eventfd_write(stall_event_fd, 1);

            stFrame.stVFrame.pMbBlk = buffers[buf.index].mb_blk;
            // A frame that starts later than predicted was encoded before its last lines arrived.
            if (!encoded || (frame_clock.settled == 0 && start_us > last_pts))
            {
                RK_U64 pts = start_us > last_pts ? start_us : last_pts + 1;
                if (send_frame(&stFrame, buffers[buf.index].mb_blk, pts, num) == RK_SUCCESS)
                    last_pts = pts;
                num++;
            }
            snapshot_serve(tmp_plane.m.fd, &stFrame, width, height);
            jpeg_stream_serve(&stFrame, width, height);

            if (ioctl(video_dev_fd, VIDIOC_QBUF, &buf) < 0)
                log_error("failure VIDIOC_QBUF: %s", strerror(errno));
        }
    cleanup:
        log_info("cleaning up video capture device %s", VIDEO_DEV);
        if (ioctl(video_dev_fd, VIDIOC_STREAMOFF, &type) < 0)
        {
            log_error("VIDIOC_STREAMOFF failed: %s", strerror(errno));
        }

        // Explicitly free V4L2 buffer queue
        struct v4l2_requestbuffers req_free;
        memset(&req_free, 0, sizeof(req_free));
        req_free.count = 0;
        req_free.type = V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE;
        req_free.memory = V4L2_MEMORY_DMABUF;

        if (ioctl(video_dev_fd, VIDIOC_REQBUFS, &req_free) < 0)
        {
            log_error("Failed to free V4L2 buffers: %s", strerror(errno));
        }

        pthread_mutex_lock(&snapshot_encode_mutex);
        snapshot_stream_active = false;
        snapshot_close_channel();
        pthread_mutex_unlock(&snapshot_encode_mutex);
        jpeg_stream_close();
        venc_stop();

        for (int i = 0; i < input_buffer_count; i++)
        {
            if (buffers[i].mb_blk != NULL)
            {
                RK_MPI_MB_ReleaseMB((buffers + i)->mb_blk);
            }
        }

        log_info("closing video capture device %s", VIDEO_DEV);
        close(video_dev_fd);
    }

    log_info("video stream thread exiting");

    set_streaming_stopped(true);

    return NULL;
}

void video_shutdown()
{
    if (should_exit == true)
    {
        log_info("shutting down in progress already");
        return;
    }
    video_stop_streaming();

    should_exit = true;
    if (sub_dev_fd > 0)
    {
        shutdown(sub_dev_fd, SHUT_RDWR);
        log_info("Closed sub_dev_fd");
    }

    if (memPool != MB_INVALID_POOLID)
    {
        RK_MPI_MB_DestroyPool(memPool);
    }
    log_info("Destroyed memory pool");

    pthread_mutex_destroy(&streaming_mutex);
    log_info("Destroyed streaming mutex");
}

static bool detect_format(void);

static void video_start_streaming_locked()
{
    log_info("starting video streaming");
    if (streaming_thread != NULL)
    {
        if (get_streaming_stopped() == false) {
            log_warn("video streaming already started");
            return;
        }
        // The thread ended by itself: a capture setup step failed (for
        // example VIDIOC_STREAMON) and it returned without being stopped. A
        // select timeout does not end it. Reap it and start a new one:
        // refusing here left video off until the app restarted.
        log_warn("video streaming thread had exited on its own; starting it again");
        pthread_join(*streaming_thread, NULL);
        free(streaming_thread);
        streaming_thread = NULL;
    }

    pthread_t *new_thread = malloc(sizeof(pthread_t));
    if (new_thread == NULL)
    {
        log_error("Failed to allocate memory for streaming thread");
        return;
    }

    set_streaming_flag(true);
    // Running from now on: a start before the thread gets going must not take
    // it for one that has ended and join it.
    set_streaming_stopped(false);
    int result = pthread_create(new_thread, NULL, run_video_stream, NULL);
    if (result != 0)
    {
        log_error("Failed to create streaming thread: %s", strerror(result));
        set_streaming_flag(false);
        set_streaming_stopped(true);
        free(new_thread);
        return;
    }

    // Only set streaming_thread after successful creation
    streaming_thread = new_thread;
}

static void wait_for_signal(void)
{
    struct v4l2_dv_timings dv_timings;
    RK_U64 deadline = get_us() + SIGNAL_LOCK_TIMEOUT_US;
    memset(&dv_timings, 0, sizeof(dv_timings));
    while (ioctl(sub_dev_fd, VIDIOC_QUERY_DV_TIMINGS, &dv_timings) != 0 && errno != ERANGE && get_us() < deadline)
        usleep(5000);
    detect_format();
}

void video_start_streaming()
{
    if (ensure_sleep_mode_disabled())
        wait_for_signal();

    pthread_mutex_lock(&video_lifecycle_mutex);
    video_start_streaming_locked();
    pthread_mutex_unlock(&video_lifecycle_mutex);
}

static void video_stop_streaming_locked()
{
    if (streaming_thread == NULL) {
        log_info("video streaming already stopped");
        return;
    }

    log_info("stopping video streaming");
    set_streaming_flag(false);

    log_info("waiting for video streaming thread to exit");
    pthread_join(*streaming_thread, NULL);
    free(streaming_thread);
    streaming_thread = NULL;

    log_info("video streaming stopped");
}

void video_stop_streaming()
{
    pthread_mutex_lock(&video_lifecycle_mutex);
    video_stop_streaming_locked();
    pthread_mutex_unlock(&video_lifecycle_mutex);
}

uint8_t video_get_streaming_status() {
    // streaming flag can be false when stopping streaming
    if (get_streaming_flag() == true) return 1;
    if (get_streaming_stopped() == false) return 2;
    return 0;
}

void video_restart_streaming()
{
    pthread_mutex_lock(&video_lifecycle_mutex);
    uint8_t streaming_status = video_get_streaming_status();
    // 0 = stopped, 1 = running, 2 = stopping

    if (streaming_status == 0)
    {
        log_info("will not restart video streaming because it's stopped");
        pthread_mutex_unlock(&video_lifecycle_mutex);
        return;
    }

    if (streaming_status == 1 || streaming_status == 2) {
        video_stop_streaming_locked();
    }

    video_start_streaming_locked();
    pthread_mutex_unlock(&video_lifecycle_mutex);
}

static pthread_mutex_t detect_mutex = PTHREAD_MUTEX_INITIALIZER;

static double timings_fps(const struct v4l2_bt_timings *bt)
{
    return (double)bt->pixelclock / ((bt->height + bt->vfrontporch + bt->vsync + bt->vbackporch) *
                                     (bt->width + bt->hfrontporch + bt->hsync + bt->hbackporch));
}

static uint32_t rounded_fps(double fps)
{
    return fps < 1 ? 1 : (uint32_t)(fps + 0.5);
}

static bool is_detected_fps(uint32_t fps)
{
    return fps <= detected_fps + 1 && fps + 1 >= detected_fps;
}

static bool detect_format(void)
{
    struct v4l2_dv_timings dv_timings;
    bool ok = true;

    pthread_mutex_lock(&detect_mutex);
    memset(&dv_timings, 0, sizeof(dv_timings));
    if (ioctl(sub_dev_fd, VIDIOC_QUERY_DV_TIMINGS, &dv_timings) != 0)
    {
        detected_signal = false;
        if (errno == ENOLINK)
        {
            // No timings could be detected because no signal was found.
            log_info("HDMI status: no signal");
            video_report_format(false, "no_signal", 0, 0, 0);
        }
        else if (errno == ENOLCK)
        {
            // The signal was unstable and the hardware could not lock on to it.
            log_info("HDMI status: no lock");
            video_report_format(false, "no_lock", 0, 0, 0);
        }
        else if (errno == ERANGE)
        {
            // Timings were found, but they are out of range of the hardware capabilities.
            log_warn("HDMI status: out of range");
            video_report_format(false, "out_of_range", 0, 0, 0);
        }
        else
        {
            log_error("error VIDIOC_QUERY_DV_TIMINGS: %s", strerror(errno));
            ok = false;
        }
    }
    else if ((uint64_t)dv_timings.bt.width * dv_timings.bt.height * 2 > input_buffer_size)
    {
        // A YUYV frame of this size, at 2 bytes for each pixel, does not
        // fit a capture buffer.
        log_warn("HDMI status: %ux%u is out of range", dv_timings.bt.width, dv_timings.bt.height);
        bool had_signal = detected_signal;
        detected_signal = false;
        video_report_format(false, "out_of_range", 0, 0, 0);
        if (had_signal)
        {
            // The capture of the previous format stops.
            video_restart_streaming();
        }
    }
    else
    {
        log_info("Active width: %d", dv_timings.bt.width);
        log_info("Active height: %d", dv_timings.bt.height);
        double frames_per_second = timings_fps(&dv_timings.bt);
        log_info("Frames per second: %.2f fps", frames_per_second);

        // Round to nearest integer for the encoder rate control. CVT-RB
        // sources land a touch under (e.g. 119.91); rounding keeps the
        // encoder sized for the nominal rate.
        uint32_t fps_int = rounded_fps(frames_per_second);
        // Tolerate ±1 fps wobble between SOURCE_CHANGE events without
        // tearing down the pipeline.
        bool fps_changed = !is_detected_fps(fps_int);
        bool should_restart = dv_timings.bt.width != detected_width || dv_timings.bt.height != detected_height || fps_changed || !detected_signal;

        detected_width = dv_timings.bt.width;
        detected_height = dv_timings.bt.height;
        detected_fps = fps_int;
        detected_signal = true;
        video_report_format(true, NULL, detected_width, detected_height, frames_per_second);

        if (should_restart) {
            log_info("restarting video streaming due to format change");
            video_restart_streaming();
        }
    }
    pthread_mutex_unlock(&detect_mutex);
    return ok;
}

static bool same_mode(const struct v4l2_bt_timings *a, const struct v4l2_bt_timings *b)
{
    return a->width == b->width && a->height == b->height && a->pixelclock == b->pixelclock &&
           V4L2_DV_BT_FRAME_WIDTH(a) == V4L2_DV_BT_FRAME_WIDTH(b) &&
           V4L2_DV_BT_FRAME_HEIGHT(a) == V4L2_DV_BT_FRAME_HEIGHT(b);
}

static bool is_detected_mode(const struct v4l2_bt_timings *bt)
{
    return detected_signal && bt->width == detected_width && bt->height == detected_height &&
           is_detected_fps(rounded_fps(timings_fps(bt)));
}

static void take_new_signal(void)
{
    struct v4l2_dv_timings timings, first;
    memset(&first, 0, sizeof(first));
    if (ioctl(sub_dev_fd, VIDIOC_QUERY_DV_TIMINGS, &first) != 0 || is_detected_mode(&first.bt))
        return;
    for (int waited_ms = 0; waited_ms < NEW_MODE_STABLE_MS; waited_ms += STALL_POLL_MS)
    {
        usleep(STALL_POLL_MS * 1000);
        memset(&timings, 0, sizeof(timings));
        if (ioctl(sub_dev_fd, VIDIOC_QUERY_DV_TIMINGS, &timings) != 0 || !same_mode(&timings.bt, &first.bt))
            return;
    }
    if (ioctl(sub_dev_fd, VIDIOC_S_DV_TIMINGS, &timings) != 0)
    {
        log_error("error VIDIOC_S_DV_TIMINGS: %s", strerror(errno));
        return;
    }
    detect_format();
}

static void wait_for_source_change(void)
{
    RK_U64 stalled_until = 0;
    while (!should_exit)
    {
        struct pollfd fds[] = {
            {.fd = sub_dev_fd, .events = POLLPRI},
            {.fd = stall_event_fd, .events = POLLIN},
        };
        bool stalled = get_us() < stalled_until;
        if (poll(fds, 2, stalled ? STALL_POLL_MS : -1) < 0 && errno != EINTR)
            return;
        if (fds[0].revents)
            return;
        eventfd_t count;
        if (fds[1].revents && eventfd_read(stall_event_fd, &count) == 0)
            stalled_until = get_us() + 2 * STALL_US;
        if (stalled)
            take_new_signal();
    }
}

void *run_detect_format(void *arg)
{
    struct v4l2_event_subscription sub;
    struct v4l2_event ev;

    memset(&sub, 0, sizeof(sub));
    sub.type = V4L2_EVENT_SOURCE_CHANGE;
    if (ioctl(sub_dev_fd, VIDIOC_SUBSCRIBE_EVENT, &sub) == -1)
    {
        log_error("cannot subscribe to event");
        goto exit;
    }

    while (!should_exit)
    {
        ensure_sleep_mode_disabled();
        if (!detect_format())
        {
            sleep(1);
            continue;
        }

        wait_for_source_change();
        memset(&ev, 0, sizeof(ev));
        if (ioctl(sub_dev_fd, VIDIOC_DQEVENT, &ev) != 0)
        {
            log_error("failed to VIDIOC_DQEVENT: %s", strerror(errno));
            break;
        }
        log_info("New event of type %u", ev.type);
        if (ev.type != V4L2_EVENT_SOURCE_CHANGE)
        {
            continue;
        }
        log_info("source change detected!");
    }
exit:
    close(sub_dev_fd);
    return NULL;
}


void video_set_quality_factor(float factor)
{
    quality_factor = factor;

    if (!venc_update_bitrate())
        video_restart_streaming();
}

float video_get_quality_factor() {
    return quality_factor;
}

void video_set_codec_type(int type) {
    codec_type = type;
}

int video_get_codec_type() {
    return codec_type;
}
