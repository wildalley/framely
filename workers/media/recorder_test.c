#include "recorder.h"
#include <assert.h>
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static void verify_audio(const char *path, unsigned sources) {
    AVFormatContext *input = NULL;
    assert(avformat_open_input(&input, path, NULL, NULL) == 0);
    assert(avformat_find_stream_info(input, NULL) >= 0);
    int audio = av_find_best_stream(input, AVMEDIA_TYPE_AUDIO, -1, -1, NULL, 0);
    if (!sources) {
        assert(audio == AVERROR_STREAM_NOT_FOUND);
        avformat_close_input(&input);
        return;
    }
    assert(audio >= 0);
    AVCodecParameters *parameters = input->streams[audio]->codecpar;
    assert(parameters->codec_id == AV_CODEC_ID_AAC && parameters->sample_rate == SP_AUDIO_RATE);
    AVCodecContext *codec = avcodec_alloc_context3(avcodec_find_decoder(AV_CODEC_ID_AAC));
    assert(codec && avcodec_parameters_to_context(codec, parameters) == 0);
    assert(avcodec_open2(codec, codec->codec, NULL) == 0);
    AVPacket *packet = av_packet_alloc();
    AVFrame *frame = av_frame_alloc();
    assert(packet && frame);
    int count = 0;
    double energy[2] = {0};
    while (av_read_frame(input, packet) >= 0) {
        if (packet->stream_index == audio) {
            assert(avcodec_send_packet(codec, packet) == 0);
            while (avcodec_receive_frame(codec, frame) == 0) {
                assert(frame->format == AV_SAMPLE_FMT_FLTP);
                for (int channel = 0; channel < 2; channel++) {
                    const float *data = (const float *)frame->data[channel];
                    for (int i = 0; i < frame->nb_samples; i++) energy[channel] += data[i] * data[i];
                }
                count += frame->nb_samples;
            }
        }
        av_packet_unref(packet);
    }
    // AAC priming and final frame padding can add up to two 1024-sample blocks.
    assert(count >= SP_AUDIO_RATE && count <= SP_AUDIO_RATE + 2048);
    for (unsigned i = 0; i < 2; i++) {
        double rms = sqrt(energy[i] / count);
        assert((sources & (1u << i)) ? (rms > 0.10 && rms < 0.20) : rms < 0.01);
    }
    av_packet_free(&packet);
    av_frame_free(&frame);
    avcodec_free_context(&codec);
    avformat_close_input(&input);
}

static void audio_recording(const char *path, unsigned sources) {
    enum { SAMPLES_PER_TICK = SP_AUDIO_RATE / 60 };
    unsigned char pixels[64 * 64 * 4] = {0};
    struct sp_recorder *r = sp_record_new((struct sp_record_options){path, 60, 1920, "mpeg4", sources});
    assert(r && sp_record_capture(r, pixels, 64, 64, 64 * 4, 1) == 0);
    assert(sp_record_begin(r, 64, 64, 1000000) == 0);
    for (int i = 0; i < 60; i++) {
        int64_t now = 1000000 + (int64_t)i * 1000000 / 60;
        if (i == 30) {
            assert(sp_record_pause(r, 1, now) == 0);
            float pause[SAMPLES_PER_TICK * SP_AUDIO_CHANNELS];
            for (int sample = 0; sample < SAMPLES_PER_TICK * SP_AUDIO_CHANNELS; sample++) pause[sample] = 0.99f;
            for (int j = 0; j < 30; j++) {
                assert(sp_record_audio(r, SP_AUDIO_PLAYBACK, pause, SAMPLES_PER_TICK) == 0);
                assert(sp_record_audio(r, SP_AUDIO_MICROPHONE, pause, SAMPLES_PER_TICK) == 0);
            }
            assert(sp_record_pause(r, 0, now + 5000000) == 0);
        }
        if (i >= 30) now += 5000000;
        assert(sp_record_tick(r, now) == 0);
        float playback[SAMPLES_PER_TICK * SP_AUDIO_CHANNELS] = {0};
        float microphone[SAMPLES_PER_TICK * SP_AUDIO_CHANNELS] = {0};
        for (int sample = 0; sample < SAMPLES_PER_TICK; sample++) {
            int n = i * SAMPLES_PER_TICK + sample;
            playback[2 * sample] = 0.22f * sin(n * 0.0575958653);
            microphone[2 * sample + 1] = 0.22f * sin(n * 0.0863937980);
        }
        assert(sp_record_audio(r, SP_AUDIO_PLAYBACK, playback, SAMPLES_PER_TICK) == 0);
        assert(sp_record_audio(r, SP_AUDIO_MICROPHONE, microphone, SAMPLES_PER_TICK) == 0);
    }
    assert(sp_record_finish(r, 7000000) == 0);
    char status[512];
    sp_record_status(r, 7000000, status, sizeof(status));
    puts(status);
    sp_record_free(r);
    verify_audio(path, sources);
}

int main(int argc,char **argv) {
    if(argc<3||argc>4)return 2;
    if(argc==4 && !strncmp(argv[3],"audio-",6)) {
        audio_recording(argv[1], (unsigned)atoi(argv[3]+6));
        return 0;
    }
    if(argc==4 && !strcmp(argv[3],"failure")) {
        unsigned char pixels[64*64*4]={0};
        struct sp_recorder *bad=sp_record_new((struct sp_record_options){argv[1],60,1920,"mpeg4",0});assert(bad);
        assert(sp_record_capture(bad,pixels,64,64,64*4,1)==0);
        int result=sp_record_begin(bad,64,64,1000000);
        if(!result)for(int i=0;i<180&&!result;i++)result=sp_record_tick(bad,1000000+(int64_t)i*1000000/60);
        if(!result)result=sp_record_finish(bad,4000000);
        assert(result<0);assert(*sp_record_error(bad));sp_record_free(bad);puts("write failure surfaced");return 0;
    }
    if(argc==4 && !strcmp(argv[3],"crop")) {
        unsigned char pixels[80*80*4];memset(pixels,180,sizeof(pixels));
        struct sp_recorder *crop=sp_record_new((struct sp_record_options){argv[1],60,1920,argv[2],0});assert(crop);
        assert(sp_record_capture(crop,pixels,80,80,80*4,1)==0);
        assert(sp_record_select(crop,16,8,64,64,80,80)==0);
        assert(sp_record_begin(crop,64,64,1000000)==0);
        for(int i=0;i<60;i++)assert(sp_record_tick(crop,1000000+(int64_t)i*1000000/60)==0);
        assert(sp_record_pause(crop,1,2000000)==0);assert(sp_record_finish(crop,7000000)==0);
        char status[512];sp_record_status(crop,7000000,status,sizeof(status));puts(status);
        sp_record_free(crop);return 0;
    }
    const int w=1920,h=1080;
    unsigned char *pixels=malloc((size_t)w*h*4);assert(pixels);
    memset(pixels,128,(size_t)w*h*4);
    struct sp_record_options options={argv[1],60,1920,argv[2],0};
    struct sp_recorder *r=sp_record_new(options);assert(r);
    assert(sp_record_frame(r,pixels,w,h,w*4,1)==0);
    if(sp_record_begin(r,w,h,1000000)<0){fprintf(stderr,"%s\n",sp_record_error(r));return 1;}
    int count=argc==4&&!strcmp(argv[3],"stress")?3600:120;
    for(int i=0;i<count;i++) {
        int64_t now=1000000+(int64_t)i*1000000/60;
        if(i==60){assert(sp_record_pause(r,1,now)==0);assert(sp_record_pause(r,0,now+5000000)==0);}
        if(i>=60)now+=5000000;
        pixels[(size_t)(i*13%w)*4]=(unsigned char)i;
        assert(sp_record_capture(r,pixels,w,h,w*4,1)==0);
        assert(sp_record_tick(r,now)==0);
    }
    int64_t end=1000000+(int64_t)count*1000000/60+5000000;
    assert(sp_record_finish(r,end)==0);
    char status[512];sp_record_status(r,end,status,sizeof(status));puts(status);
    sp_record_free(r);free(pixels);return 0;
}
