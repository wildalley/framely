// Windows Graphics Capture CPU-frame bridge, Windows 10 1903+.
// Build with MSVC and the Windows SDK (C++/WinRT); no injected DLLs/hooks.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <shellapi.h>
#include <d3d11.h>
#include <dxgi1_2.h>
#include <windows.graphics.capture.interop.h>
#include <windows.graphics.directx.direct3d11.interop.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Graphics.Capture.h>
#include <winrt/Windows.Graphics.DirectX.h>
#include <winrt/Windows.Graphics.DirectX.Direct3D11.h>
#include <atomic>
#include <chrono>
#include <cstdint>
#include <cstdlib>
#include <iostream>
#include <memory>
#include <mutex>
#include <sstream>
#include <string>
#include <stdexcept>
#include <thread>
#include <vector>
#include "frame_protocol.h"
#ifdef SCREENPIN_RECORD
#include <mmreg.h>
#include <mmdeviceapi.h>
#include <audioclient.h>
#include <future>
#include "../media/recorder.h"
static int64_t recordNow(){return std::chrono::duration_cast<std::chrono::microseconds>(std::chrono::steady_clock::now().time_since_epoch()).count();}
static constexpr GUID kSubFormatIEEEFloat={0x00000003,0x0000,0x0010,{0x80,0x00,0x00,0xaa,0x00,0x38,0x9b,0x71}};
#endif

using namespace winrt;
using namespace winrt::Windows::Graphics::Capture;
using namespace winrt::Windows::Graphics::DirectX;
using namespace winrt::Windows::Graphics::DirectX::Direct3D11;

struct Monitor { HMONITOR handle; MONITORINFOEXW info; bool underMouse; };
static std::mutex outputMutex;
static bool writeAll(const void* data, size_t length) {
    auto p=static_cast<const uint8_t*>(data);
    while(length) { DWORD written=0; if(!WriteFile(GetStdHandle(STD_OUTPUT_HANDLE),p,static_cast<DWORD>(length),&written,nullptr)||!written)return false; p+=written;length-=written; }
    return true;
}
static void replyLocked(uint32_t id,const std::string& error) {
    uint32_t header[]={0x31435053,static_cast<uint32_t>(error.size()),error.empty()?0u:1u,id};
    writeAll(header,sizeof(header));if(!error.empty())writeAll(error.data(),error.size());
}
static void reply(uint32_t id,const std::string& error) {std::lock_guard<std::mutex> lock(outputMutex);replyLocked(id,error);}
static std::vector<Monitor> monitors() {
    std::vector<Monitor> list; POINT mouse{};GetCursorPos(&mouse);HMONITOR under=MonitorFromPoint(mouse,MONITOR_DEFAULTTONEAREST);
    EnumDisplayMonitors(nullptr,nullptr,[](HMONITOR monitor,HDC,LPRECT,LPARAM arg)->BOOL {
        auto list=reinterpret_cast<std::vector<Monitor>*>(arg);MONITORINFOEXW info{};info.cbSize=sizeof(info);
        if(GetMonitorInfoW(monitor,reinterpret_cast<MONITORINFO*>(&info)))list->push_back({monitor,info,false});return TRUE;
    },reinterpret_cast<LPARAM>(&list));
    for(auto& m:list)m.underMouse=m.handle==under;return list;
}

#ifdef SCREENPIN_RECORD
// Captures system playback (WASAPI loopback) or default microphone as 48 kHz
// stereo float32 via Windows' built-in shared-mode converter and feeds sp_recorder.
struct WasapiCapture {
    std::mutex lifecycleMutex;
    std::atomic<bool> stopFlag{false};
    std::atomic<bool> paused{false};
    std::thread worker;
    bool running=false;

    bool start(unsigned source,std::shared_ptr<sp_recorder> rec) {
        std::lock_guard<std::mutex> guard(lifecycleMutex);
        if(running)return true;
        stopFlag=false;
        std::promise<bool> ready;
        auto fut=ready.get_future();
        worker=std::thread([this,source,rec,ready=std::move(ready)]() mutable {
            HRESULT co=CoInitializeEx(nullptr,COINIT_MULTITHREADED);
            auto finishInit=[&](bool ok){ready.set_value(ok);};
            com_ptr<IMMDeviceEnumerator> enumerator;
            com_ptr<IMMDevice> device;
            com_ptr<IAudioClient> client;
            com_ptr<IAudioCaptureClient> capture;
            bool playback=(source==SP_AUDIO_PLAYBACK);
            HRESULT hr=CoCreateInstance(__uuidof(MMDeviceEnumerator),nullptr,CLSCTX_ALL,__uuidof(IMMDeviceEnumerator),enumerator.put_void());
            if(SUCCEEDED(hr))hr=enumerator->GetDefaultAudioEndpoint(playback?eRender:eCapture,eConsole,device.put());
            if(SUCCEEDED(hr))hr=device->Activate(__uuidof(IAudioClient),CLSCTX_ALL,nullptr,client.put_void());
            WAVEFORMATEXTENSIBLE fmt{};
            fmt.Format.wFormatTag=WAVE_FORMAT_EXTENSIBLE;
            fmt.Format.nChannels=SP_AUDIO_CHANNELS;
            fmt.Format.nSamplesPerSec=SP_AUDIO_RATE;
            fmt.Format.wBitsPerSample=32;
            fmt.Format.nBlockAlign=SP_AUDIO_CHANNELS*sizeof(float);
            fmt.Format.nAvgBytesPerSec=SP_AUDIO_RATE*fmt.Format.nBlockAlign;
            fmt.Format.cbSize=sizeof(WAVEFORMATEXTENSIBLE)-sizeof(WAVEFORMATEX);
            fmt.Samples.wValidBitsPerSample=32;
            fmt.dwChannelMask=SPEAKER_FRONT_LEFT|SPEAKER_FRONT_RIGHT;
            fmt.SubFormat=kSubFormatIEEEFloat;
            DWORD streamFlags=AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM|AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY;
            if(playback)streamFlags|=AUDCLNT_STREAMFLAGS_LOOPBACK;
            if(SUCCEEDED(hr))hr=client->Initialize(AUDCLNT_SHAREMODE_SHARED,streamFlags,1000000,0,reinterpret_cast<const WAVEFORMATEX*>(&fmt),nullptr);
            if(SUCCEEDED(hr))hr=client->GetService(__uuidof(IAudioCaptureClient),capture.put_void());
            if(SUCCEEDED(hr))hr=client->Start();
            if(FAILED(hr)){
                finishInit(false);
                if(SUCCEEDED(co))CoUninitialize();
                return;
            }
            finishInit(true);
            std::vector<float> silence;
            while(!stopFlag.load(std::memory_order_relaxed)) {
                UINT32 packetFrames=0;
                if(FAILED(capture->GetNextPacketSize(&packetFrames)))break;
                if(packetFrames==0){std::this_thread::sleep_for(std::chrono::milliseconds(5));continue;}
                while(packetFrames>0&&!stopFlag.load(std::memory_order_relaxed)) {
                    BYTE* data=nullptr;UINT32 frames=0;DWORD flags=0;
                    if(FAILED(capture->GetBuffer(&data,&frames,&flags,nullptr,nullptr)))break;
                    if(frames>0&&!paused.load(std::memory_order_relaxed)) {
                        const float* samples=nullptr;
                        if(flags&AUDCLNT_BUFFERFLAGS_SILENT) {
                            size_t need=static_cast<size_t>(frames)*SP_AUDIO_CHANNELS;
                            if(silence.size()<need)silence.assign(need,0.0f);
                            samples=silence.data();
                        } else if(data) {
                            samples=reinterpret_cast<const float*>(data);
                        }
                        if(samples) {
                            std::lock_guard<std::mutex> lock(outputMutex);
                            if(sp_record_active(rec.get()))sp_record_audio(rec.get(),source,samples,static_cast<int>(frames));
                        }
                    }
                    capture->ReleaseBuffer(frames);
                    if(FAILED(capture->GetNextPacketSize(&packetFrames)))break;
                }
            }
            client->Stop();
            capture=nullptr;client=nullptr;device=nullptr;enumerator=nullptr;
            if(SUCCEEDED(co))CoUninitialize();
        });
        if(!fut.get()) {
            if(worker.joinable())worker.join();
            return false;
        }
        running=true;
        return true;
    }

    // Must be called without holding outputMutex to avoid deadlocking the audio thread.
    void stop() {
        std::lock_guard<std::mutex> guard(lifecycleMutex);
        stopFlag=true;
        if(worker.joinable())worker.join();
        running=false;
    }

    void setPaused(bool p){paused=p;}
};
#endif

struct InputControl {
#ifdef SCREENPIN_RECORD
    std::shared_ptr<sp_recorder> recording;
    bool recordingStarted=false;
    int fps=60;
    unsigned audioFlags=0;
    int64_t statusSent=0;
    WasapiCapture playbackAudio;
    WasapiCapture micAudio;
    void stopAudio(){playbackAudio.stop();micAudio.stop();}
#endif
    RECT monitor; HMONITOR handle; DWORD owner; HWND target=nullptr; POINT last{};
    std::chrono::steady_clock::time_point lastScrollAt{};
    std::atomic<bool> stop{false};
    struct sp_region region{}; // Read/write only while holding outputMutex.
    uint32_t sourceWidth=0,sourceHeight=0;
    std::string scroll(int x,int y) {
        MONITORINFO current{};current.cbSize=sizeof(current);
        if(!GetMonitorInfoW(handle,&current)||!EqualRect(&current.rcMonitor,&monitor))return "屏幕布局已变化，请重新开始长截图";
        if(x<0||y<0||x>=monitor.right-monitor.left||y>=monitor.bottom-monitor.top)return "滚动位置超出屏幕";
        auto now=std::chrono::steady_clock::now();
        // Reset previous target tracking after a pause or idle gap so resuming
        // automatic scroll from the floating controller does not fail immediately.
        if(target && now-lastScrollAt>std::chrono::seconds(2))target=nullptr;
        POINT point{monitor.left+x,monitor.top+y},cursor{};GetCursorPos(&cursor);
        if(target && (std::abs(cursor.x-last.x)>48||std::abs(cursor.y-last.y)>48)) {target=nullptr;return "鼠标已移开，自动滚动暂停；可手动滚动或重新启用自动模式";}
        HWND candidate=GetAncestor(WindowFromPoint(point),GA_ROOT);DWORD pid=0;GetWindowThreadProcessId(candidate,&pid);
        if(!candidate||pid==owner||pid==GetCurrentProcessId())return "滚动区域被 Framely 窗口遮挡，请移动或隐藏窗口";
        if(target && candidate!=target){target=nullptr;return "目标窗口已变化，自动滚动暂停";}
        if(!SetCursorPos(point.x,point.y)){target=nullptr;return "无法定位滚动位置";}
        // Best-effort foreground activation: hidden child workers are often blocked
        // by Windows' foreground lock, while Windows 10/11 still delivers wheel
        // events directly to the hovered window under the cursor.
        if(GetForegroundWindow()!=candidate)SetForegroundWindow(candidate);
        if(cursor.x!=point.x||cursor.y!=point.y)std::this_thread::sleep_for(std::chrono::milliseconds(15));
        INPUT input{};input.type=INPUT_MOUSE;input.mi.dwFlags=MOUSEEVENTF_WHEEL;input.mi.mouseData=static_cast<DWORD>(-WHEEL_DELTA);
        if(SendInput(1,&input,sizeof(input))!=1){target=nullptr;return "Windows 拒绝了滚轮输入，目标程序可能以管理员权限运行；可使用手动滚动";}
        target=candidate;last=point;lastScrollAt=std::chrono::steady_clock::now();return {};
    }
};

int main(int argc,char** argv) {
    // CRT narrow argv follows the system code page; FFmpeg paths are UTF-8.
    // Keep recordings named in Chinese (and other Unicode paths) lossless.
    int count=0;LPWSTR *wide=CommandLineToArgvW(GetCommandLineW(),&count);
    if(!wide)return 2;
    std::vector<std::string> utf8;utf8.reserve(count);
    for(int i=0;i<count;i++)utf8.push_back(to_string(wide[i]));
    LocalFree(wide);
    std::vector<char*> arguments;for(auto& arg:utf8)arguments.push_back(arg.data());
    arguments.push_back(nullptr);argc=count;argv=arguments.data();
    if(argc==2&&std::string(argv[1])=="--protocol-version"){std::cout<<"2\n";return 0;}
    SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    try {
        auto screens=monitors();
        if(argc==2 && std::string(argv[1])=="--list") {
            std::cout<<"[";
            for(size_t i=0;i<screens.size();i++) {if(i)std::cout<<",";auto r=screens[i].info.rcMonitor;
                std::cout<<"{\"id\":"<<i+1<<",\"name\":\"Display "<<i+1<<" ("<<r.right-r.left<<"x"<<r.bottom-r.top<<")\",\"underMouse\":"<<(screens[i].underMouse?"true":"false")<<"}";}
            std::cout<<"]";return 0;
        }
        int selected=0,protocol=1;DWORD owner=0;
#ifdef SCREENPIN_RECORD
        sp_record_options recording{nullptr,60,1920,"auto",0};
#endif
        for(int i=1;i+1<argc;i+=2) {if(std::string(argv[i])=="--monitor")selected=std::atoi(argv[i+1]);else if(std::string(argv[i])=="--owner-pid")owner=std::strtoul(argv[i+1],nullptr,10);else if(std::string(argv[i])=="--protocol")protocol=std::atoi(argv[i+1]);
#ifdef SCREENPIN_RECORD
            else if(std::string(argv[i])=="--record")recording.path=argv[i+1];
            else if(std::string(argv[i])=="--fps")recording.fps=std::atoi(argv[i+1]);
            else if(std::string(argv[i])=="--max-edge")recording.max_edge=std::atoi(argv[i+1]);
            else if(std::string(argv[i])=="--codec")recording.codec=argv[i+1];
            else if(std::string(argv[i])=="--audio")recording.audio=static_cast<unsigned>(std::strtoul(argv[i+1],nullptr,10));
#endif
            else return 2;}
        if(protocol!=1&&protocol!=2)return 2;
        if(screens.empty())throw std::runtime_error("No displays are available");
        if(selected==0){for(size_t i=0;i<screens.size();i++)if(screens[i].underMouse)selected=static_cast<int>(i)+1;}
        if(selected<1||static_cast<size_t>(selected)>screens.size())throw std::runtime_error("Selected display is unavailable");
        auto monitor=screens[selected-1];
        init_apartment(apartment_type::multi_threaded);
        if(!GraphicsCaptureSession::IsSupported())throw std::runtime_error("Windows Graphics Capture is unavailable");
        com_ptr<ID3D11Device> device;com_ptr<ID3D11DeviceContext> context;
        HRESULT hr=D3D11CreateDevice(nullptr,D3D_DRIVER_TYPE_HARDWARE,nullptr,D3D11_CREATE_DEVICE_BGRA_SUPPORT,nullptr,0,D3D11_SDK_VERSION,device.put(),nullptr,context.put());
        if(FAILED(hr))hr=D3D11CreateDevice(nullptr,D3D_DRIVER_TYPE_WARP,nullptr,D3D11_CREATE_DEVICE_BGRA_SUPPORT,nullptr,0,D3D11_SDK_VERSION,device.put(),nullptr,context.put());
        check_hresult(hr);
        auto dxgi=device.as<IDXGIDevice>();com_ptr<::IInspectable> inspectable;
        check_hresult(CreateDirect3D11DeviceFromDXGIDevice(dxgi.get(),inspectable.put()));
        auto graphicsDevice=inspectable.as<IDirect3DDevice>();
        GraphicsCaptureItem item{nullptr};auto interop=get_activation_factory<GraphicsCaptureItem,IGraphicsCaptureItemInterop>();
        check_hresult(interop->CreateForMonitor(monitor.handle,guid_of<GraphicsCaptureItem>(),put_abi(item)));
        auto size=item.Size();
        if(size.Width<=0||size.Height<=0||size.Width>16384||size.Height>16384||static_cast<uint64_t>(size.Width)*size.Height>32000000)throw std::runtime_error("Display exceeds capture limits");
        auto pool=Direct3D11CaptureFramePool::CreateFreeThreaded(graphicsDevice,DirectXPixelFormat::B8G8R8A8UIntNormalized,2,size);
        auto session=pool.CreateCaptureSession(item);
        try{session.IsCursorCaptureEnabled(false);}catch(hresult_error const&){}
        session.StartCapture();
        auto control=std::make_shared<InputControl>();control->monitor=monitor.info.rcMonitor;control->handle=monitor.handle;control->owner=owner;
#ifdef SCREENPIN_RECORD
        control->recording=std::shared_ptr<sp_recorder>(sp_record_new(recording),sp_record_free);
        if(!control->recording)throw std::runtime_error("Invalid recording options");
        control->fps=recording.fps;
        control->audioFlags=recording.audio;
        try{session.IsCursorCaptureEnabled(true);}catch(hresult_error const&){}
#endif
        control->sourceWidth=static_cast<uint32_t>(size.Width);control->sourceHeight=static_cast<uint32_t>(size.Height);
        std::thread([control,protocol] {
            char line[256];
            while(std::cin.getline(line,sizeof(line))) {
                if(protocol==2&&!strncmp(line,"crop ",5)) {
                    std::lock_guard<std::mutex> lock(outputMutex);struct sp_region next{};
                    if(sp_parse_crop(line,control->sourceWidth,control->sourceHeight,&next)<0)replyLocked(next.generation,"Invalid crop or changed source size");
#ifdef SCREENPIN_RECORD
                    else if(control->recordingStarted || sp_record_select(control->recording.get(),next.x,next.y,next.width,next.height,control->sourceWidth,control->sourceHeight)<0)replyLocked(next.generation,"Cannot change recording region");
#endif
                    else {control->region=next;replyLocked(next.generation,{});}
                    continue;
                }
                std::istringstream input(line);std::string command;uint32_t id;int x,y;
#ifdef SCREENPIN_RECORD
                if(input>>command>>id) {
                    int result=-1;
                    std::string errMsg;
                    if(command=="record") {
                        bool startedNow=false;
                        {
                            std::lock_guard<std::mutex> lock(outputMutex);
                            auto r=control->recording.get();
                            if(control->region.generation) {
                                result=sp_record_begin(r,control->region.width,control->region.height,recordNow());
                                if(!result){control->recordingStarted=true;startedNow=true;}
                            }
                        }
                        if(startedNow) {
                            if((control->audioFlags&SP_AUDIO_PLAYBACK)&&!control->playbackAudio.start(SP_AUDIO_PLAYBACK,control->recording))
                                std::cerr<<"Cannot start Windows system audio loopback\n";
                            if((control->audioFlags&SP_AUDIO_MICROPHONE)&&!control->micAudio.start(SP_AUDIO_MICROPHONE,control->recording))
                                std::cerr<<"Cannot start Windows microphone capture\n";
                        }
                    } else if(command=="pause") {
                        std::lock_guard<std::mutex> lock(outputMutex);
                        result=sp_record_pause(control->recording.get(),1,recordNow());
                        if(!result){control->playbackAudio.setPaused(true);control->micAudio.setPaused(true);}
                    } else if(command=="resume") {
                        std::lock_guard<std::mutex> lock(outputMutex);
                        result=sp_record_pause(control->recording.get(),0,recordNow());
                        if(!result){control->playbackAudio.setPaused(false);control->micAudio.setPaused(false);}
                    } else if(command=="mic-on") {
                        bool allowed=false;
                        {
                            std::lock_guard<std::mutex> lock(outputMutex);
                            allowed=sp_record_active(control->recording.get())&&(control->audioFlags&SP_AUDIO_LIVE_MIC)!=0;
                        }
                        if(allowed) {
                            if(control->micAudio.start(SP_AUDIO_MICROPHONE,control->recording))result=0;
                            else errMsg="Cannot start Windows microphone";
                        }
                    } else if(command=="mic-off") {
                        bool allowed=false;
                        {
                            std::lock_guard<std::mutex> lock(outputMutex);
                            allowed=sp_record_active(control->recording.get())&&(control->audioFlags&SP_AUDIO_LIVE_MIC)!=0;
                        }
                        if(allowed) {
                            control->micAudio.stop();
                            std::lock_guard<std::mutex> lock(outputMutex);
                            sp_record_clear_microphone(control->recording.get());
                            result=0;
                        }
                    } else if(command=="finish") {
                        control->stopAudio();
                        std::lock_guard<std::mutex> lock(outputMutex);
                        result=sp_record_finish(control->recording.get(),recordNow());
                    }
                    std::lock_guard<std::mutex> lock(outputMutex);
                    auto r=control->recording.get();
                    if(!result){char status[512];sp_record_status(r,recordNow(),status,sizeof(status));uint32_t h[]={0x31525053,static_cast<uint32_t>(strlen(status)),0,0};if(!writeAll(h,sizeof(h))||!writeAll(status,strlen(status)))control->stop=true;}
                    if(result<0&&errMsg.empty())errMsg=*sp_record_error(r)?sp_record_error(r):"Invalid recording state";
                    replyLocked(id,result<0?errMsg:"");
                }
#else
                if(input>>command>>id>>x>>y && command=="scroll")reply(id,control->scroll(x,y));
#endif
            }
            control->stop=true;
        }).detach();
        com_ptr<ID3D11Texture2D> staging;
        uint32_t stagingWidth=0,stagingHeight=0;
        auto last=std::chrono::steady_clock::now()-std::chrono::seconds(1);
        while(!control->stop) {
#ifdef SCREENPIN_RECORD
            {
                std::lock_guard<std::mutex> lock(outputMutex);auto r=control->recording.get();auto stamp=recordNow();
                if(sp_record_tick(r,stamp)<0)throw std::runtime_error(sp_record_error(r));
                if(control->recordingStarted&&stamp-control->statusSent>=250000) {
                    char status[512];sp_record_status(r,stamp,status,sizeof(status));control->statusSent=stamp;
                    uint32_t header[]={0x31525053,static_cast<uint32_t>(strlen(status)),0,0};
                    if(!writeAll(header,sizeof(header))||!writeAll(status,strlen(status)))break;
                }
            }
#endif
            auto frame=pool.TryGetNextFrame();if(!frame){
#ifdef SCREENPIN_RECORD
                std::this_thread::sleep_for(std::chrono::milliseconds(2));
#else
                std::this_thread::sleep_for(std::chrono::milliseconds(20));
#endif
                continue;
            }
            auto content=frame.ContentSize();if(content.Width!=size.Width||content.Height!=size.Height)throw std::runtime_error("Display size changed; start capture again");
            int interval=120000;
#ifdef SCREENPIN_RECORD
            {std::lock_guard<std::mutex> lock(outputMutex);if(control->recordingStarted)interval=1000000/control->fps;}
#endif
            auto now=std::chrono::steady_clock::now();if(now-last<std::chrono::microseconds(interval)){frame.Close();continue;}
#ifdef SCREENPIN_RECORD
            if(now-last<std::chrono::microseconds(interval*2))last+=std::chrono::microseconds(interval);else last=now;
#else
            last=now;
#endif
            auto access=frame.Surface().as<::Windows::Graphics::DirectX::Direct3D11::IDirect3DDxgiInterfaceAccess>();com_ptr<ID3D11Texture2D> texture;
            check_hresult(access->GetInterface(__uuidof(ID3D11Texture2D),texture.put_void()));
            // Serialize crop acknowledgment with frame emission. After its
            // reply, no older-region frame can enter the output stream.
            std::unique_lock<std::mutex> outputLock(outputMutex);
            auto region=control->region;
            uint32_t x=region.generation?region.x:0,y0=region.generation?region.y:0;
            uint32_t width=region.generation?region.width:static_cast<uint32_t>(size.Width),height=region.generation?region.height:static_cast<uint32_t>(size.Height);
            if(!staging||stagingWidth!=width||stagingHeight!=height){staging=nullptr;D3D11_TEXTURE2D_DESC desc{};texture->GetDesc(&desc);desc.Width=width;desc.Height=height;desc.Usage=D3D11_USAGE_STAGING;desc.BindFlags=0;desc.MiscFlags=0;desc.CPUAccessFlags=D3D11_CPU_ACCESS_READ;check_hresult(device->CreateTexture2D(&desc,nullptr,staging.put()));stagingWidth=width;stagingHeight=height;}
            D3D11_BOX box{x,y0,0,x+width,y0+height,1};
            context->CopySubresourceRegion(staging.get(),0,0,0,0,texture.get(),0,&box);
            D3D11_MAPPED_SUBRESOURCE map{};check_hresult(context->Map(staging.get(),0,D3D11_MAP_READ,0,&map));
            bool okay=true;
#ifdef SCREENPIN_RECORD
            auto pixels=static_cast<const uint8_t*>(map.pData);
            int result=sp_record_capture(control->recording.get(),pixels,width,height,map.RowPitch,1);
            if(result<0){context->Unmap(staging.get(),0);throw std::runtime_error(sp_record_error(control->recording.get()));}
            if(!control->recordingStarted)
#endif
            {uint32_t header[]={protocol==2?0x32465053u:0x31465053u,width,height,1,x,y0,static_cast<uint32_t>(size.Width),static_cast<uint32_t>(size.Height),region.generation};
                okay=writeAll(header,protocol==2?sizeof(header):16);
                for(uint32_t y=0;okay&&y<height;y++)okay=writeAll(static_cast<const uint8_t*>(map.pData)+static_cast<size_t>(y)*map.RowPitch,static_cast<size_t>(width)*4);}
            context->Unmap(staging.get(),0);frame.Close();if(!okay)break;
        }
#ifdef SCREENPIN_RECORD
        control->stopAudio();
        {std::lock_guard<std::mutex> lock(outputMutex);auto r=control->recording.get();if(sp_record_active(r)&&sp_record_finish(r,recordNow())<0)std::cerr<<sp_record_error(r)<<"\n";}
#endif
        session.Close();pool.Close();return 0;
    }catch(hresult_error const& error){std::cerr<<to_string(error.message())<<" (Windows Graphics Capture requires Windows 10 1903+)\n";return 1;}
    catch(std::exception const& error){std::cerr<<error.what()<<"\n";return 1;}
}
