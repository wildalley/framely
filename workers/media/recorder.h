#ifndef SCREENPIN_RECORDER_H
#define SCREENPIN_RECORDER_H
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
struct sp_recorder;
enum { SP_AUDIO_PLAYBACK = 1, SP_AUDIO_MICROPHONE = 2, SP_AUDIO_LIVE_MIC = 4, SP_AUDIO_RATE = 48000, SP_AUDIO_CHANNELS = 2 };
struct sp_record_options { const char *path; int fps, max_edge; const char *codec; unsigned audio; };
struct sp_recorder *sp_record_new(struct sp_record_options options);
void sp_record_free(struct sp_recorder *r);
int sp_record_select(struct sp_recorder *r, int x, int y, int width, int height, int source_width, int source_height);
int sp_record_begin(struct sp_recorder *r, int width, int height, int64_t now);
int sp_record_frame(struct sp_recorder *r, const uint8_t *pixels, int width, int height, int stride, int format);
int sp_record_capture(struct sp_recorder *r, const uint8_t *pixels, int width, int height, int stride, int format);
int sp_record_tick(struct sp_recorder *r, int64_t now);
int sp_record_audio(struct sp_recorder *r, unsigned source, const float *samples, int frames);
void sp_record_clear_microphone(struct sp_recorder *r);
int sp_record_pause(struct sp_recorder *r, int paused, int64_t now);
int sp_record_finish(struct sp_recorder *r, int64_t now);
int sp_record_active(const struct sp_recorder *r);
const char *sp_record_error(const struct sp_recorder *r);
void sp_record_status(struct sp_recorder *r, int64_t now, char *json, unsigned size);
#ifdef __cplusplus
}
#endif
#endif
