// pescoop dinput8.dll proxy for PES 2013 (32-bit). ADR-0003.
// Forwards to chained patch DLL (dinput8_chain.dll) or system
// SysWOW64 dinput8.dll. Wraps IDirectInput8/IDirectInputDevice8
// to count input polls (frame counter), hash captured state, and
// report to pescoop.exe over loopback UDP 127.0.0.1:27515.
// Observe only: no game memory writes, no input substitution yet.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <winsock2.h>
#include <ws2tcpip.h>
#include <dinput.h>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <atomic>
#include <cstdlib>
// No libstdc++ dependency: game folder must need nothing else.
void* operator new(size_t n) { return malloc(n); }
void operator delete(void* p) noexcept { free(p); }
void operator delete(void* p, size_t) noexcept { free(p); }

#pragma comment(lib, "ws2_32.lib")

namespace {
HMODULE g_real = nullptr;
std::atomic<uint64_t> g_polls{0};
std::atomic<uint64_t> g_frames{0};
std::atomic<uint32_t> g_seq{0};
std::atomic<uint32_t> g_hash{0};
SOCKET g_sock = INVALID_SOCKET;
sockaddr_in g_bridge{};
char g_dir[MAX_PATH] = {};

void Log(const char* msg) {
    char path[MAX_PATH];
    snprintf(path, sizeof(path), "%s\\pescoop_dll.log", g_dir);
    FILE* f = fopen(path, "a");
    if (!f) return;
    fprintf(f, "[%lu] %s\n", GetTickCount(), msg);
    fclose(f);
}

uint32_t Fnv(const void* data, size_t n) {
    const uint8_t* p = (const uint8_t*)data;
    uint32_t h = 2166136261u;
    for (size_t i = 0; i < n; i++) { h ^= p[i]; h *= 16777619u; }
    return h;
}

// Wire layout mirrored in internal/dllbridge (48 bytes LE).
#pragma pack(push, 1)
struct Packet {
    char magic[4]; uint8_t ver; uint8_t kind; uint16_t pad;
    uint32_t seq; uint64_t frame; uint64_t tick_ms; uint64_t polls;
    uint32_t state_hash; uint16_t buttons; int16_t lx; int16_t ly; uint16_t pad2;
};
#pragma pack(pop)
static_assert(sizeof(Packet) == 48, "packet layout");

void Send(uint8_t kind) {
    if (g_sock == INVALID_SOCKET) return;
    Packet p{};
    memcpy(p.magic, "PSCP", 4);
    p.ver = 1; p.kind = kind;
    p.seq = ++g_seq;
    p.frame = g_frames.load();
    p.tick_ms = GetTickCount64();
    p.polls = g_polls.load();
    p.state_hash = g_hash.load();
    sendto(g_sock, (const char*)&p, sizeof(p), 0,
           (sockaddr*)&g_bridge, sizeof(g_bridge));
}

DWORD WINAPI Heartbeat(void*) {
    for (;;) { Send(2); Sleep(250); } // KindFrame
}

void InitNet() {
    WSADATA wsa;
    if (WSAStartup(MAKEWORD(2, 2), &wsa) != 0) return;
    g_sock = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    g_bridge.sin_family = AF_INET;
    g_bridge.sin_port = htons(27515);
    inet_pton(AF_INET, "127.0.0.1", &g_bridge.sin_addr);
    CreateThread(nullptr, 0, Heartbeat, nullptr, 0, nullptr);
}

HMODULE LoadReal() {
    if (g_real) return g_real;
    char path[MAX_PATH];
    snprintf(path, sizeof(path), "%s\\dinput8_chain.dll", g_dir);
    g_real = LoadLibraryA(path);
    if (!g_real) {
        char sys[MAX_PATH];
        GetSystemWow64DirectoryA(sys, MAX_PATH);
        snprintf(path, sizeof(path), "%s\\dinput8.dll", sys);
        g_real = LoadLibraryA(path);
    }
    if (g_real) Log("real dinput8 loaded (chain or SysWOW64)");
    else Log("ERROR: real dinput8 not found");
    return g_real;
}

template <typename T> T RealFn(const char* name) {
    HMODULE m = LoadReal();
    return m ? (T)GetProcAddress(m, name) : nullptr;
}

// --- Device wrapper: forward all, intercept Poll/GetDeviceState ---
struct DeviceWrap : IDirectInputDevice8A {
    IDirectInputDevice8A* real;
    std::atomic<long> refs{1};
    explicit DeviceWrap(IDirectInputDevice8A* r) : real(r) {}
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID id, void** o) override {
        if (id == IID_IUnknown || id == IID_IDirectInputDevice8A) {
            *o = this; AddRef(); return S_OK;
        }
        return real->QueryInterface(id, o);
    }
    ULONG STDMETHODCALLTYPE AddRef() override { return ++refs; }
    ULONG STDMETHODCALLTYPE Release() override {
        long n = --refs;
        if (n == 0) { real->Release(); delete this; }
        return n;
    }
    HRESULT STDMETHODCALLTYPE GetCapabilities(LPDIDEVCAPS c) override { return real->GetCapabilities(c); }
    HRESULT STDMETHODCALLTYPE EnumObjects(LPDIENUMDEVICEOBJECTSCALLBACKA cb, LPVOID r, DWORD f) override { return real->EnumObjects(cb, r, f); }
    HRESULT STDMETHODCALLTYPE GetProperty(REFGUID g, LPDIPROPHEADER h) override { return real->GetProperty(g, h); }
    HRESULT STDMETHODCALLTYPE SetProperty(REFGUID g, LPCDIPROPHEADER h) override { return real->SetProperty(g, h); }
    HRESULT STDMETHODCALLTYPE Acquire() override { return real->Acquire(); }
    HRESULT STDMETHODCALLTYPE Unacquire() override { return real->Unacquire(); }
    HRESULT STDMETHODCALLTYPE GetDeviceState(DWORD size, LPVOID data) override {
        HRESULT hr = real->GetDeviceState(size, data);
        if (SUCCEEDED(hr) && data) {
            g_polls++;
            g_frames++;
            g_hash = Fnv(data, size);
            if ((g_polls.load() % 60) == 0) Send(3); // KindInput ~1/s
        }
        return hr;
    }
    HRESULT STDMETHODCALLTYPE GetDeviceData(DWORD s, LPDIDEVICEOBJECTDATA d, LPDWORD e, DWORD f) override { return real->GetDeviceData(s, d, e, f); }
    HRESULT STDMETHODCALLTYPE SetDataFormat(LPCDIDATAFORMAT f) override { return real->SetDataFormat(f); }
    HRESULT STDMETHODCALLTYPE SetEventNotification(HANDLE e) override { return real->SetEventNotification(e); }
    HRESULT STDMETHODCALLTYPE SetCooperativeLevel(HWND w, DWORD f) override { return real->SetCooperativeLevel(w, f); }
    HRESULT STDMETHODCALLTYPE GetObjectInfo(LPDIDEVICEOBJECTINSTANCEA i, DWORD o, DWORD h) override { return real->GetObjectInfo(i, o, h); }
    HRESULT STDMETHODCALLTYPE GetDeviceInfo(LPDIDEVICEINSTANCEA i) override { return real->GetDeviceInfo(i); }
    HRESULT STDMETHODCALLTYPE RunControlPanel(HWND w, DWORD f) override { return real->RunControlPanel(w, f); }
    HRESULT STDMETHODCALLTYPE Initialize(HINSTANCE i, DWORD v, REFGUID g) override { return real->Initialize(i, v, g); }
    HRESULT STDMETHODCALLTYPE CreateEffect(REFGUID g, LPCDIEFFECT e, LPDIRECTINPUTEFFECT* o, LPUNKNOWN u) override { return real->CreateEffect(g, e, o, u); }
    HRESULT STDMETHODCALLTYPE EnumEffects(LPDIENUMEFFECTSCALLBACKA cb, LPVOID r, DWORD t) override { return real->EnumEffects(cb, r, t); }
    HRESULT STDMETHODCALLTYPE GetEffectInfo(LPDIEFFECTINFOA i, REFGUID g) override { return real->GetEffectInfo(i, g); }
    HRESULT STDMETHODCALLTYPE GetForceFeedbackState(LPDWORD s) override { return real->GetForceFeedbackState(s); }
    HRESULT STDMETHODCALLTYPE SendForceFeedbackCommand(DWORD f) override { return real->SendForceFeedbackCommand(f); }
    HRESULT STDMETHODCALLTYPE EnumCreatedEffectObjects(LPDIENUMCREATEDEFFECTOBJECTSCALLBACK cb, LPVOID r, DWORD f) override { return real->EnumCreatedEffectObjects(cb, r, f); }
    HRESULT STDMETHODCALLTYPE Escape(LPDIEFFESCAPE e) override { return real->Escape(e); }
    HRESULT STDMETHODCALLTYPE Poll() override { return real->Poll(); }
    HRESULT STDMETHODCALLTYPE SendDeviceData(DWORD s, LPCDIDEVICEOBJECTDATA d, LPDWORD e, DWORD f) override { return real->SendDeviceData(s, d, e, f); }
    HRESULT STDMETHODCALLTYPE EnumEffectsInFile(LPCSTR f, LPDIENUMEFFECTSINFILECALLBACK cb, LPVOID r, DWORD fl) override { return real->EnumEffectsInFile(f, cb, r, fl); }
    HRESULT STDMETHODCALLTYPE WriteEffectToFile(LPCSTR f, DWORD e, LPDIFILEEFFECT ef, DWORD fl) override { return real->WriteEffectToFile(f, e, ef, fl); }
    HRESULT STDMETHODCALLTYPE BuildActionMap(LPDIACTIONFORMATA f, LPCSTR u, DWORD fl) override { return real->BuildActionMap(f, u, fl); }
    HRESULT STDMETHODCALLTYPE SetActionMap(LPDIACTIONFORMATA f, LPCSTR u, DWORD fl) override { return real->SetActionMap(f, u, fl); }
    HRESULT STDMETHODCALLTYPE GetImageInfo(LPDIDEVICEIMAGEINFOHEADERA h) override { return real->GetImageInfo(h); }
};

// --- IDirectInput8 wrapper: wrap CreateDevice results ---
struct DIWrap : IDirectInput8A {
    IDirectInput8A* real;
    std::atomic<long> refs{1};
    explicit DIWrap(IDirectInput8A* r) : real(r) {}
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID id, void** o) override {
        if (id == IID_IUnknown || id == IID_IDirectInput8A) { *o = this; AddRef(); return S_OK; }
        return real->QueryInterface(id, o);
    }
    ULONG STDMETHODCALLTYPE AddRef() override { return ++refs; }
    ULONG STDMETHODCALLTYPE Release() override {
        long n = --refs;
        if (n == 0) { real->Release(); delete this; }
        return n;
    }
    HRESULT STDMETHODCALLTYPE CreateDevice(REFGUID guid, LPDIRECTINPUTDEVICE8A* out, LPUNKNOWN u) override {
        HRESULT hr = real->CreateDevice(guid, out, u);
        if (SUCCEEDED(hr) && out && *out) {
            Log("CreateDevice wrapped");
            *out = new DeviceWrap(*out);
        }
        return hr;
    }
    HRESULT STDMETHODCALLTYPE EnumDevices(DWORD t, LPDIENUMDEVICESCALLBACKA cb, LPVOID r, DWORD f) override { return real->EnumDevices(t, cb, r, f); }
    HRESULT STDMETHODCALLTYPE GetDeviceStatus(REFGUID g) override { return real->GetDeviceStatus(g); }
    HRESULT STDMETHODCALLTYPE RunControlPanel(HWND w, DWORD f) override { return real->RunControlPanel(w, f); }
    HRESULT STDMETHODCALLTYPE Initialize(HINSTANCE i, DWORD v) override { return real->Initialize(i, v); }
    HRESULT STDMETHODCALLTYPE FindDevice(REFGUID c, LPCSTR n, LPGUID g) override { return real->FindDevice(c, n, g); }
    HRESULT STDMETHODCALLTYPE EnumDevicesBySemantics(LPCSTR u, LPDIACTIONFORMATA f, LPDIENUMDEVICESBYSEMANTICSCBA cb, LPVOID r, DWORD fl) override { return real->EnumDevicesBySemantics(u, f, cb, r, fl); }
    HRESULT STDMETHODCALLTYPE ConfigureDevices(LPDICONFIGUREDEVICESCALLBACK cb, LPDICONFIGUREDEVICESPARAMSA p, DWORD f, LPVOID r) override { return real->ConfigureDevices(cb, p, f, r); }
};
DWORD WINAPI InitThread(void*) { InitNet(); Send(1); return 0; }
} // namespace

extern "C" {

HRESULT WINAPI DirectInput8Create(HINSTANCE inst, DWORD ver, REFIID id, LPVOID* out, LPUNKNOWN u) {
    using Fn = HRESULT(WINAPI*)(HINSTANCE, DWORD, REFIID, LPVOID*, LPUNKNOWN);
    Fn fn = RealFn<Fn>("DirectInput8Create");
    if (!fn) return E_FAIL;
    HRESULT hr = fn(inst, ver, id, out, u);
    Log("DirectInput8Create called");
    Send(1); // KindHello
    if (SUCCEEDED(hr) && out && *out && id == IID_IDirectInput8A)
        *out = new DIWrap((IDirectInput8A*)*out);
    return hr;
}

HRESULT WINAPI DllCanUnloadNow() {
    using Fn = HRESULT(WINAPI*)();
    Fn fn = RealFn<Fn>("DllCanUnloadNow");
    return fn ? fn() : S_FALSE;
}
HRESULT WINAPI DllGetClassObject(REFCLSID c, REFIID i, LPVOID* o) {
    using Fn = HRESULT(WINAPI*)(REFCLSID, REFIID, LPVOID*);
    Fn fn = RealFn<Fn>("DllGetClassObject");
    return fn ? fn(c, i, o) : CLASS_E_CLASSNOTAVAILABLE;
}
HRESULT WINAPI DllRegisterServer() {
    using Fn = HRESULT(WINAPI*)();
    Fn fn = RealFn<Fn>("DllRegisterServer");
    return fn ? fn() : E_FAIL;
}
HRESULT WINAPI DllUnregisterServer() {
    using Fn = HRESULT(WINAPI*)();
    Fn fn = RealFn<Fn>("DllUnregisterServer");
    return fn ? fn() : E_FAIL;
}

BOOL WINAPI DllMain(HINSTANCE inst, DWORD reason, LPVOID) {
    if (reason == DLL_PROCESS_ATTACH) {
        DisableThreadLibraryCalls(inst);
        GetModuleFileNameA(inst, g_dir, MAX_PATH);
        char* slash = strrchr(g_dir, '\\');
        if (slash) *slash = 0;
        Log("pescoop dinput8 proxy loaded");
        CreateThread(nullptr, 0, InitThread, nullptr, 0, nullptr);
    }
    return TRUE;
}
} // extern "C"
