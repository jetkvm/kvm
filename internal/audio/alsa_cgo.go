//go:build linux && cgo

package audio

/*
#cgo LDFLAGS: -ldl

#include <dlfcn.h>
#include <errno.h>
#include <poll.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct _snd_pcm snd_pcm_t;
typedef struct _snd_pcm_hw_params snd_pcm_hw_params_t;
typedef struct _snd_pcm_sw_params snd_pcm_sw_params_t;
typedef struct _snd_ctl snd_ctl_t;
typedef struct _snd_ctl_elem_id snd_ctl_elem_id_t;
typedef struct _snd_ctl_elem_value snd_ctl_elem_value_t;
typedef long snd_pcm_sframes_t;
typedef unsigned long snd_pcm_uframes_t;

enum {
	JK_SND_PCM_STREAM_PLAYBACK = 0,
	JK_SND_PCM_STREAM_CAPTURE = 1,
	JK_SND_CTL_ELEM_IFACE_MIXER = 2,
	JK_SND_PCM_ACCESS_RW_INTERLEAVED = 3,
	JK_SND_PCM_FORMAT_S16_LE = 2,
	JK_SND_PCM_NONBLOCK = 1,
};

typedef struct {
	void *lib;
	int (*pcm_open)(snd_pcm_t **pcm, const char *name, int stream, int mode);
	int (*pcm_close)(snd_pcm_t *pcm);
	size_t (*hw_params_sizeof)(void);
	size_t (*sw_params_sizeof)(void);
	int (*hw_params_any)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params);
	int (*hw_params_set_access)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params, int access);
	int (*hw_params_set_format)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params, int format);
	int (*hw_params_set_channels)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params, unsigned int channels);
	int (*hw_params_set_rate)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params, unsigned int rate, int dir);
	int (*hw_params_set_period_size)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params, snd_pcm_uframes_t val, int dir);
	int (*hw_params_set_buffer_size)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params, snd_pcm_uframes_t val);
	int (*hw_params)(snd_pcm_t *pcm, snd_pcm_hw_params_t *params);
	int (*sw_params_current)(snd_pcm_t *pcm, snd_pcm_sw_params_t *params);
	int (*sw_params_set_start_threshold)(snd_pcm_t *pcm, snd_pcm_sw_params_t *params, snd_pcm_uframes_t val);
	int (*sw_params_set_avail_min)(snd_pcm_t *pcm, snd_pcm_sw_params_t *params, snd_pcm_uframes_t val);
	int (*sw_params_get_boundary)(const snd_pcm_sw_params_t *params, snd_pcm_uframes_t *val);
	int (*sw_params_set_silence_threshold)(snd_pcm_t *pcm, snd_pcm_sw_params_t *params, snd_pcm_uframes_t val);
	int (*sw_params_set_silence_size)(snd_pcm_t *pcm, snd_pcm_sw_params_t *params, snd_pcm_uframes_t val);
	int (*sw_params)(snd_pcm_t *pcm, snd_pcm_sw_params_t *params);
	int (*pcm_prepare)(snd_pcm_t *pcm);
	int (*pcm_start)(snd_pcm_t *pcm);
	int (*pcm_poll_descriptors)(snd_pcm_t *pcm, struct pollfd *pfds, unsigned int space);
	snd_pcm_sframes_t (*pcm_avail_update)(snd_pcm_t *pcm);
	snd_pcm_sframes_t (*pcm_readi)(snd_pcm_t *pcm, void *buffer, snd_pcm_uframes_t size);
	int (*pcm_recover)(snd_pcm_t *pcm, int err, int silent);
	snd_pcm_sframes_t (*pcm_writei)(snd_pcm_t *pcm, const void *buffer, snd_pcm_uframes_t size);
	int (*pcm_delay)(snd_pcm_t *pcm, snd_pcm_sframes_t *delayp);
	int (*pcm_drop)(snd_pcm_t *pcm);
	int (*ctl_open)(snd_ctl_t **ctl, const char *name, int mode);
	int (*ctl_close)(snd_ctl_t *ctl);
	size_t (*ctl_elem_id_sizeof)(void);
	size_t (*ctl_elem_value_sizeof)(void);
	void (*ctl_elem_id_set_interface)(snd_ctl_elem_id_t *id, int iface);
	void (*ctl_elem_id_set_name)(snd_ctl_elem_id_t *id, const char *name);
	void (*ctl_elem_value_set_id)(snd_ctl_elem_value_t *value, const snd_ctl_elem_id_t *id);
	int (*ctl_elem_read)(snd_ctl_t *ctl, snd_ctl_elem_value_t *value);
	long (*ctl_elem_value_get_integer)(const snd_ctl_elem_value_t *value, unsigned int idx);
	int (*ctl_elem_value_get_boolean)(const snd_ctl_elem_value_t *value, unsigned int idx);
	int (*ctl_convert_to_dB)(snd_ctl_t *ctl, const snd_ctl_elem_id_t *id, long volume, long *db_gain);
	const char *(*strerror)(int errnum);
} jk_alsa_api;

typedef struct {
	snd_pcm_t *pcm;
	unsigned int channels;
	snd_pcm_uframes_t period_frames;
} jk_alsa_capture;

static jk_alsa_api jk_alsa;
static int jk_alsa_loaded = 0;
static pthread_mutex_t jk_alsa_load_lock = PTHREAD_MUTEX_INITIALIZER;

static int jk_load_sym(void **target, const char *name) {
	*target = dlsym(jk_alsa.lib, name);
	return *target == NULL ? -1 : 0;
}

static int jk_alsa_load_locked(char *errbuf, int errbuf_len) {
	if (jk_alsa_loaded) {
		return 0;
	}

	jk_alsa.lib = dlopen("libasound.so.2", RTLD_NOW | RTLD_LOCAL);
	if (jk_alsa.lib == NULL) {
		snprintf(errbuf, errbuf_len, "dlopen libasound.so.2 failed: %s", dlerror());
		return -1;
	}

	int err = 0;
	err |= jk_load_sym((void **)&jk_alsa.pcm_open, "snd_pcm_open");
	err |= jk_load_sym((void **)&jk_alsa.pcm_close, "snd_pcm_close");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_sizeof, "snd_pcm_hw_params_sizeof");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_sizeof, "snd_pcm_sw_params_sizeof");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_any, "snd_pcm_hw_params_any");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_set_access, "snd_pcm_hw_params_set_access");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_set_format, "snd_pcm_hw_params_set_format");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_set_channels, "snd_pcm_hw_params_set_channels");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_set_rate, "snd_pcm_hw_params_set_rate");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_set_period_size, "snd_pcm_hw_params_set_period_size");
	err |= jk_load_sym((void **)&jk_alsa.hw_params_set_buffer_size, "snd_pcm_hw_params_set_buffer_size");
	err |= jk_load_sym((void **)&jk_alsa.hw_params, "snd_pcm_hw_params");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_current, "snd_pcm_sw_params_current");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_set_start_threshold, "snd_pcm_sw_params_set_start_threshold");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_set_avail_min, "snd_pcm_sw_params_set_avail_min");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_get_boundary, "snd_pcm_sw_params_get_boundary");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_set_silence_threshold, "snd_pcm_sw_params_set_silence_threshold");
	err |= jk_load_sym((void **)&jk_alsa.sw_params_set_silence_size, "snd_pcm_sw_params_set_silence_size");
	err |= jk_load_sym((void **)&jk_alsa.sw_params, "snd_pcm_sw_params");
	err |= jk_load_sym((void **)&jk_alsa.pcm_prepare, "snd_pcm_prepare");
	err |= jk_load_sym((void **)&jk_alsa.pcm_start, "snd_pcm_start");
	err |= jk_load_sym((void **)&jk_alsa.pcm_poll_descriptors, "snd_pcm_poll_descriptors");
	err |= jk_load_sym((void **)&jk_alsa.pcm_avail_update, "snd_pcm_avail_update");
	err |= jk_load_sym((void **)&jk_alsa.pcm_readi, "snd_pcm_readi");
	err |= jk_load_sym((void **)&jk_alsa.pcm_recover, "snd_pcm_recover");
	err |= jk_load_sym((void **)&jk_alsa.pcm_writei, "snd_pcm_writei");
	err |= jk_load_sym((void **)&jk_alsa.pcm_delay, "snd_pcm_delay");
	err |= jk_load_sym((void **)&jk_alsa.pcm_drop, "snd_pcm_drop");
	err |= jk_load_sym((void **)&jk_alsa.ctl_open, "snd_ctl_open");
	err |= jk_load_sym((void **)&jk_alsa.ctl_close, "snd_ctl_close");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_id_sizeof, "snd_ctl_elem_id_sizeof");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_value_sizeof, "snd_ctl_elem_value_sizeof");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_id_set_interface, "snd_ctl_elem_id_set_interface");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_id_set_name, "snd_ctl_elem_id_set_name");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_value_set_id, "snd_ctl_elem_value_set_id");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_read, "snd_ctl_elem_read");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_value_get_integer, "snd_ctl_elem_value_get_integer");
	err |= jk_load_sym((void **)&jk_alsa.ctl_elem_value_get_boolean, "snd_ctl_elem_value_get_boolean");
	err |= jk_load_sym((void **)&jk_alsa.ctl_convert_to_dB, "snd_ctl_convert_to_dB");
	err |= jk_load_sym((void **)&jk_alsa.strerror, "snd_strerror");
	if (err != 0) {
		snprintf(errbuf, errbuf_len, "failed to load required ALSA symbol");
		return -1;
	}

	jk_alsa_loaded = 1;
	return 0;
}

static int jk_alsa_load(char *errbuf, int errbuf_len) {
	pthread_mutex_lock(&jk_alsa_load_lock);
	int rc = jk_alsa_load_locked(errbuf, errbuf_len);
	pthread_mutex_unlock(&jk_alsa_load_lock);
	return rc;
}

static void jk_set_error(char *errbuf, int errbuf_len, const char *op, int err) {
	if (jk_alsa.strerror) {
		snprintf(errbuf, errbuf_len, "%s: %s", op, jk_alsa.strerror(err));
	} else {
		snprintf(errbuf, errbuf_len, "%s: %d", op, err);
	}
}

static int jk_configure_pcm(snd_pcm_t *pcm, int format, unsigned int rate, unsigned int channels, snd_pcm_uframes_t period, snd_pcm_uframes_t buffer_frames, snd_pcm_uframes_t start_threshold, int start, char *errbuf, int errbuf_len) {
	int err = 0;
	snd_pcm_hw_params_t *hw = calloc(1, jk_alsa.hw_params_sizeof());
	snd_pcm_sw_params_t *sw = calloc(1, jk_alsa.sw_params_sizeof());
	if (hw == NULL || sw == NULL) {
		free(hw);
		free(sw);
		snprintf(errbuf, errbuf_len, "failed to allocate ALSA params");
		return -ENOMEM;
	}

	err = jk_alsa.hw_params_any(pcm, hw);
	if (err < 0) goto fail_hw_any;
	err = jk_alsa.hw_params_set_access(pcm, hw, JK_SND_PCM_ACCESS_RW_INTERLEAVED);
	if (err < 0) goto fail_access;
	err = jk_alsa.hw_params_set_format(pcm, hw, format);
	if (err < 0) goto fail_format;
	err = jk_alsa.hw_params_set_channels(pcm, hw, channels);
	if (err < 0) goto fail_channels;
	err = jk_alsa.hw_params_set_rate(pcm, hw, rate, 0);
	if (err < 0) goto fail_rate;

	err = jk_alsa.hw_params_set_period_size(pcm, hw, period, 0);
	if (err < 0) goto fail_period;

	err = jk_alsa.hw_params_set_buffer_size(pcm, hw, buffer_frames);
	if (err < 0) goto fail_buffer;

	err = jk_alsa.hw_params(pcm, hw);
	if (err < 0) goto fail_hw;

	if (start_threshold == 0) {
		start_threshold = period;
	}
	err = jk_alsa.sw_params_current(pcm, sw);
	if (err < 0) goto fail_sw_current;
	err = jk_alsa.sw_params_set_start_threshold(pcm, sw, start_threshold);
	if (err < 0) goto fail_start;
	err = jk_alsa.sw_params_set_avail_min(pcm, sw, period);
	if (err < 0) goto fail_avail;
	err = jk_alsa.sw_params(pcm, sw);
	if (err < 0) goto fail_sw;
	err = jk_alsa.pcm_prepare(pcm);
	if (err < 0) goto fail_prepare;
	if (!start) {
		free(hw);
		free(sw);
		return 0;
	}
	err = jk_alsa.pcm_start(pcm);
	if (err < 0) goto fail_start_stream;

	free(hw);
	free(sw);
	return 0;

fail_start_stream:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_start", err); goto fail;
fail_prepare:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_prepare", err); goto fail;
fail_sw:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_sw_params", err); goto fail;
fail_avail:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_sw_params_set_avail_min", err); goto fail;
fail_start:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_sw_params_set_start_threshold", err); goto fail;
fail_sw_current:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_sw_params_current", err); goto fail;
fail_hw:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params", err); goto fail;
fail_buffer:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_set_buffer_size", err); goto fail;
fail_period:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_set_period_size", err); goto fail;
fail_rate:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_set_rate", err); goto fail;
fail_channels:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_set_channels", err); goto fail;
fail_format:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_set_format", err); goto fail;
fail_access:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_set_access", err); goto fail;
fail_hw_any:
	jk_set_error(errbuf, errbuf_len, "snd_pcm_hw_params_any", err); goto fail;
fail:
	free(hw);
	free(sw);
	return err;
}

static jk_alsa_capture *jk_alsa_capture_open(const char *device, int format, unsigned int rate, unsigned int channels, unsigned long period_frames, unsigned int periods, char *errbuf, int errbuf_len) {
	if (jk_alsa_load(errbuf, errbuf_len) != 0) {
		return NULL;
	}

	jk_alsa_capture *capture = calloc(1, sizeof(jk_alsa_capture));
	if (capture == NULL) {
		snprintf(errbuf, errbuf_len, "failed to allocate capture");
		return NULL;
	}

	int err = jk_alsa.pcm_open(&capture->pcm, device, JK_SND_PCM_STREAM_CAPTURE, JK_SND_PCM_NONBLOCK);
	if (err < 0) {
		jk_set_error(errbuf, errbuf_len, "snd_pcm_open", err);
		free(capture);
		return NULL;
	}

	err = jk_configure_pcm(capture->pcm, format, rate, channels, period_frames, period_frames * periods, 0, 1, errbuf, errbuf_len);
	if (err < 0) {
		jk_alsa.pcm_close(capture->pcm);
		free(capture);
		return NULL;
	}

	capture->channels = channels;
	capture->period_frames = period_frames;
	return capture;
}

static int jk_alsa_capture_fd(jk_alsa_capture *capture) {
	struct pollfd pfd;
	if (jk_alsa.pcm_poll_descriptors(capture->pcm, &pfd, 1) != 1) {
		return -1;
	}
	return pfd.fd;
}

static int jk_alsa_capture_read(jk_alsa_capture *capture, void *buffer, unsigned long frames) {
	snd_pcm_sframes_t rc = jk_alsa.pcm_avail_update(capture->pcm);
	if (rc >= 0 && (unsigned long)rc < frames) {
		return 0;
	}
	if (rc >= 0) {
		rc = jk_alsa.pcm_readi(capture->pcm, buffer, frames);
	}
	if (rc >= 0) {
		return (int)rc;
	}
	if (rc == -EAGAIN) {
		return 0;
	}
	if (jk_alsa.pcm_recover(capture->pcm, (int)rc, 1) < 0) {
		return (int)rc;
	}
	jk_alsa.pcm_start(capture->pcm);
	return 0;
}

static void jk_alsa_capture_close(jk_alsa_capture *capture) {
	if (capture == NULL) {
		return;
	}
	if (capture->pcm != NULL) {
		jk_alsa.pcm_close(capture->pcm);
	}
	free(capture);
}

typedef struct {
	snd_pcm_t *pcm;
	snd_ctl_t *ctl;
	snd_ctl_elem_id_t *switch_id;
	snd_ctl_elem_id_t *volume_id;
	snd_ctl_elem_value_t *value;
} jk_alsa_playback;

static void jk_alsa_playback_close(jk_alsa_playback *p) {
	if (p == NULL) {
		return;
	}
	if (p->pcm != NULL) {
		jk_alsa.pcm_close(p->pcm);
	}
	if (p->ctl != NULL) {
		jk_alsa.ctl_close(p->ctl);
	}
	free(p->switch_id);
	free(p->volume_id);
	free(p->value);
	free(p);
}

static snd_ctl_elem_id_t *jk_mixer_id(const char *name) {
	snd_ctl_elem_id_t *id = calloc(1, jk_alsa.ctl_elem_id_sizeof());
	if (id != NULL) {
		jk_alsa.ctl_elem_id_set_interface(id, JK_SND_CTL_ELEM_IFACE_MIXER);
		jk_alsa.ctl_elem_id_set_name(id, name);
	}
	return id;
}

static int jk_playback_zero_played(snd_pcm_t *pcm) {
	snd_pcm_sw_params_t *sw = calloc(1, jk_alsa.sw_params_sizeof());
	if (sw == NULL) {
		return -ENOMEM;
	}
	snd_pcm_uframes_t boundary = 0;
	int err = jk_alsa.sw_params_current(pcm, sw);
	if (err >= 0) err = jk_alsa.sw_params_get_boundary(sw, &boundary);
	if (err >= 0) err = jk_alsa.sw_params_set_silence_threshold(pcm, sw, 0);
	if (err >= 0) err = jk_alsa.sw_params_set_silence_size(pcm, sw, boundary);
	if (err >= 0) err = jk_alsa.sw_params(pcm, sw);
	free(sw);
	return err;
}

static jk_alsa_playback *jk_alsa_playback_open(const char *device, const char *control, unsigned int rate, unsigned long period_frames, unsigned long buffer_frames, unsigned long start_threshold, char *errbuf, int errbuf_len) {
	if (jk_alsa_load(errbuf, errbuf_len) != 0) {
		return NULL;
	}
	jk_alsa_playback *p = calloc(1, sizeof(jk_alsa_playback));
	if (p == NULL) {
		snprintf(errbuf, errbuf_len, "failed to allocate playback");
		return NULL;
	}
	int err = jk_alsa.pcm_open(&p->pcm, device, JK_SND_PCM_STREAM_PLAYBACK, JK_SND_PCM_NONBLOCK);
	if (err < 0) {
		p->pcm = NULL;
		jk_set_error(errbuf, errbuf_len, "snd_pcm_open", err);
		jk_alsa_playback_close(p);
		return NULL;
	}
	err = jk_configure_pcm(p->pcm, JK_SND_PCM_FORMAT_S16_LE, rate, 1, period_frames, buffer_frames, start_threshold, 0, errbuf, errbuf_len);
	if (err < 0) {
		jk_alsa_playback_close(p);
		return NULL;
	}
	err = jk_playback_zero_played(p->pcm);
	if (err < 0) {
		jk_set_error(errbuf, errbuf_len, "snd_pcm_sw_params_set_silence_size", err);
		jk_alsa_playback_close(p);
		return NULL;
	}
	if (jk_alsa.ctl_open(&p->ctl, control, 0) < 0) {
		p->ctl = NULL;
		return p;
	}
	p->switch_id = jk_mixer_id("PCM Playback Switch");
	p->volume_id = jk_mixer_id("PCM Playback Volume");
	p->value = calloc(1, jk_alsa.ctl_elem_value_sizeof());
	return p;
}

static int jk_alsa_playback_write(jk_alsa_playback *p, const int16_t *pcm, unsigned long frames) {
	snd_pcm_sframes_t rc = jk_alsa.pcm_writei(p->pcm, pcm, frames);
	if (rc == -EAGAIN) {
		return 0;
	}
	if (rc == -ESTRPIPE) {
		return -EPIPE;
	}
	return (int)rc;
}

static int jk_alsa_playback_queued(jk_alsa_playback *p, long *frames) {
	snd_pcm_sframes_t delay = 0;
	int err = jk_alsa.pcm_delay(p->pcm, &delay);
	if (err == -ESTRPIPE) {
		return -EPIPE;
	}
	*frames = delay;
	return err;
}

static int jk_alsa_playback_reset(jk_alsa_playback *p) {
	jk_alsa.pcm_drop(p->pcm);
	return jk_alsa.pcm_prepare(p->pcm);
}

static int jk_alsa_playback_gain(jk_alsa_playback *p, int *muted, long *centi_db) {
	if (p->ctl == NULL || p->switch_id == NULL || p->volume_id == NULL || p->value == NULL) {
		return -ENODEV;
	}
	jk_alsa.ctl_elem_value_set_id(p->value, p->switch_id);
	int err = jk_alsa.ctl_elem_read(p->ctl, p->value);
	if (err < 0) {
		return err;
	}
	*muted = !jk_alsa.ctl_elem_value_get_boolean(p->value, 0);
	jk_alsa.ctl_elem_value_set_id(p->value, p->volume_id);
	err = jk_alsa.ctl_elem_read(p->ctl, p->value);
	if (err < 0) {
		return err;
	}
	long raw = jk_alsa.ctl_elem_value_get_integer(p->value, 0);
	return jk_alsa.ctl_convert_to_dB(p->ctl, p->volume_id, raw, centi_db);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

type alsaPlayback struct {
	handle *C.jk_alsa_playback
}

func OpenMicrophone(device, control string) (*Microphone, error) {
	cDevice := C.CString(device)
	defer C.free(unsafe.Pointer(cDevice))
	cControl := C.CString(control)
	defer C.free(unsafe.Pointer(cControl))

	errBuf := make([]byte, 256)
	handle := C.jk_alsa_playback_open(
		cDevice,
		cControl,
		C.uint(MicSampleRate),
		C.ulong(micBufferFrames/micBufferPeriods),
		C.ulong(micBufferFrames),
		C.ulong(2*micPeriodFrames),
		(*C.char)(unsafe.Pointer(&errBuf[0])),
		C.int(len(errBuf)),
	)
	if handle == nil {
		return nil, fmt.Errorf("%s", C.GoString((*C.char)(unsafe.Pointer(&errBuf[0]))))
	}
	return newMicrophone(&alsaPlayback{handle: handle}, time.Now()), nil
}

func (m *Microphone) Run(ctx context.Context) error {
	return m.run(ctx, time.Now)
}

func (m *Microphone) Close() {
	m.out.Close()
}

func alsaError(op string, rc C.int) error {
	if rc == -C.EPIPE {
		return ErrUnderrun
	}
	return fmt.Errorf("%s: %w", op, syscall.Errno(-rc))
}

func (p *alsaPlayback) Queued() (int, error) {
	var frames C.long
	if rc := C.jk_alsa_playback_queued(p.handle, &frames); rc < 0 {
		return 0, alsaError("snd_pcm_delay", rc)
	}
	return max(int(frames), 0), nil
}

func (p *alsaPlayback) Write(pcm []int16) (int, error) {
	if len(pcm) == 0 {
		return 0, nil
	}
	rc := C.jk_alsa_playback_write(p.handle, (*C.int16_t)(unsafe.Pointer(&pcm[0])), C.ulong(len(pcm)))
	if rc < 0 {
		return 0, alsaError("snd_pcm_writei", rc)
	}
	return int(rc), nil
}

func (p *alsaPlayback) Reset() error {
	if rc := C.jk_alsa_playback_reset(p.handle); rc < 0 {
		return alsaError("snd_pcm_prepare", rc)
	}
	return nil
}

func (p *alsaPlayback) HostGain() (HostGain, bool) {
	var muted C.int
	var centiDB C.long
	if rc := C.jk_alsa_playback_gain(p.handle, &muted, &centiDB); rc < 0 {
		return HostGain{}, false
	}
	return HostGain{Muted: muted != 0, VolumeDB: float64(centiDB) / 100}, true
}

func (p *alsaPlayback) Close() {
	if p.handle != nil {
		C.jk_alsa_playback_close(p.handle)
		p.handle = nil
	}
}

const captureIdleWait = 100 * time.Millisecond

type ALSACapture struct {
	handle      unsafe.Pointer
	ready       *os.File
	readyConn   syscall.RawConn
	pcm16       []int16
	pcmu        []byte
	g722        []byte
	mono16k     []int16
	g722Encoder *G722Encoder
}

func OpenALSACapture(device string) (*ALSACapture, error) {
	cDevice := C.CString(device)
	defer C.free(unsafe.Pointer(cDevice))

	errBuf := make([]byte, 256)
	handle := C.jk_alsa_capture_open(
		cDevice,
		C.int(C.JK_SND_PCM_FORMAT_S16_LE),
		C.uint(CaptureSampleRate),
		C.uint(CaptureChannels),
		C.ulong(CaptureFrameSize),
		C.uint(captureBufferFrames/CaptureFrameSize),
		(*C.char)(unsafe.Pointer(&errBuf[0])),
		C.int(len(errBuf)),
	)
	if handle == nil {
		return nil, fmt.Errorf("%s", C.GoString((*C.char)(unsafe.Pointer(&errBuf[0]))))
	}

	ready, conn, err := pollablePCM(int(C.jk_alsa_capture_fd(handle)))
	if err != nil {
		C.jk_alsa_capture_close(handle)
		return nil, err
	}

	capture := &ALSACapture{
		handle:      unsafe.Pointer(handle),
		ready:       ready,
		readyConn:   conn,
		pcmu:        make([]byte, PCMUFrameSize),
		g722:        make([]byte, G722EncodedFrameSize),
		mono16k:     make([]int16, G722InputFrameSize),
		g722Encoder: NewG722Encoder(),
		pcm16:       make([]int16, CaptureFrameSize*CaptureChannels),
	}
	return capture, nil
}

func (c *ALSACapture) ReadEncoded(codec Codec) ([]byte, error) {
	if err := c.readPCM(); err != nil {
		return nil, err
	}

	switch codec {
	case CodecG722:
		return c.encodeG722(), nil
	case CodecPCMU:
		return c.encodePCMU(), nil
	default:
		return nil, fmt.Errorf("unsupported audio codec: %s", codec)
	}
}

// readPCM fills c.pcm16 with exactly CaptureFrameSize stereo frames from ALSA.
// Returns ErrNoAudioData on a short or empty read so the caller emits no frame
// for this cycle (the encoders depend on the full buffer being valid).
func (c *ALSACapture) readPCM() error {
	if err := c.ready.SetReadDeadline(time.Now().Add(captureIdleWait)); err != nil {
		return err
	}
	var rc C.int
	err := c.readyConn.Read(func(uintptr) bool {
		rc = C.jk_alsa_capture_read(
			(*C.jk_alsa_capture)(c.handle),
			unsafe.Pointer(&c.pcm16[0]),
			C.ulong(CaptureFrameSize),
		)
		return rc != 0
	})
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return ErrNoAudioData
	}
	if err != nil {
		return err
	}
	if rc < 0 {
		return fmt.Errorf("snd_pcm_readi: %d", int(rc))
	}
	if int(rc) < CaptureFrameSize {
		return ErrNoAudioData
	}
	return nil
}

func pollablePCM(pcmFD int) (*os.File, syscall.RawConn, error) {
	if pcmFD < 0 {
		return nil, nil, errors.New("snd_pcm_poll_descriptors: no descriptor")
	}
	fd, err := syscall.Dup(pcmFD)
	if err != nil {
		return nil, nil, fmt.Errorf("dup pcm descriptor: %w", err)
	}
	syscall.CloseOnExec(fd)
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, nil, fmt.Errorf("pcm descriptor nonblock: %w", err)
	}
	ready := os.NewFile(uintptr(fd), "pcm")
	conn, err := ready.SyscallConn()
	if err == nil {
		err = ready.SetReadDeadline(time.Time{})
	}
	if err != nil {
		ready.Close()
		return nil, nil, fmt.Errorf("pcm descriptor is not pollable: %w", err)
	}
	return ready, conn, nil
}

// encodePCMU downsamples 48 kHz stereo to 8 kHz mono (6 stereo pairs → 1
// sample) and mu-law encodes each. Sum across all source samples before the
// single divide keeps every LSB of precision.
func (c *ALSACapture) encodePCMU() []byte {
	const pairsPerSample = 6
	for i := 0; i < PCMUFrameSize; i++ {
		base := i * pairsPerSample * CaptureChannels
		var sum int32
		for j := 0; j < pairsPerSample*CaptureChannels; j++ {
			sum += int32(c.pcm16[base+j])
		}
		c.pcmu[i] = LinearToPCMU(int16(sum / (pairsPerSample * CaptureChannels)))
	}
	return c.pcmu
}

// encodeG722 downsamples 48 kHz stereo to 16 kHz mono (3 stereo pairs → 1
// sample) then runs the G.722 encoder.
func (c *ALSACapture) encodeG722() []byte {
	const pairsPerSample = 3
	for i := 0; i < G722InputFrameSize; i++ {
		base := i * pairsPerSample * CaptureChannels
		var sum int32
		for j := 0; j < pairsPerSample*CaptureChannels; j++ {
			sum += int32(c.pcm16[base+j])
		}
		c.mono16k[i] = int16(sum / (pairsPerSample * CaptureChannels))
	}

	n := c.g722Encoder.Encode(c.g722, c.mono16k)
	return c.g722[:n]
}

func (c *ALSACapture) Close() error {
	if c.ready != nil {
		c.ready.Close()
		c.ready = nil
	}
	if c.handle != nil {
		C.jk_alsa_capture_close((*C.jk_alsa_capture)(c.handle))
		c.handle = nil
	}
	return nil
}
