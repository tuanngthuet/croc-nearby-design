// Exercise the real JNI entry points with engine calls recorded at the ABI
// boundary. Go-only lifecycle tests cannot catch an Android callback calling
// DisconnectNearby after the media engine has already stopped correctly.
#include "../../main/cpp/native_bridge.cpp"
#include <cassert>

static int mediaStops=0, cancellations=0, disconnects=0, destroys=0;
extern "C" {
char* CrocEngineSavedCommand(uint64_t,char*){return nullptr;}
char* CrocEngineSavedStatus(uint64_t){return nullptr;}
uint64_t CrocEngineSavedBackground(char*){return 0;}
int CrocEnginePushMedia(uint64_t,void*,int,uint64_t,int){return 0;}
int CrocEngineReadMedia(uint64_t,void*,int,uint64_t*,int*){return 0;}
char* CrocEngineMediaStatus(uint64_t){return nullptr;}
char* CrocEnginePollRemoteInput(uint64_t){return nullptr;}
char* CrocEngineAllowRemoteControl(uint64_t,int){return nullptr;}
int CrocEngineMediaVideoFormat(uint64_t,int,int){return 1;}
void CrocEngineFreeString(char*){}
void CrocEngineMediaStop(uint64_t value){assert(value==41);++mediaStops;}
void CrocEngineDestroy(uint64_t){++destroys;}
int CrocEngineCancel(uint64_t,char*){++cancellations;return 1;}
void CrocEngineDisconnectNearby(uint64_t){++disconnects;}
char* CrocEnginePollPlatform(){return nullptr;}
void CrocEngineReplyPlatform(char*){}
void CrocEngineBluetoothState(char*){}
void CrocEngineBLESessionState(char*){}
void CrocEngineDiscoveryNetworks(char*){}
void CrocEngineWiFiDirectState(char*){}
void CrocEngineObserveBLE(uint64_t,char*){}
int CrocEngineTransferActive(uint64_t){return 1;}
}

int main(){
 JNI_FN(attach)(nullptr,nullptr,41);
 // Button stop and the resulting MediaProjection.onStop may both fire.
 JNI_FN(stopMedia)(nullptr,nullptr);
 JNI_FN(stopMedia)(nullptr,nullptr);
 assert(mediaStops==2);
 assert(cancellations==0 && disconnects==0 && destroys==0);
 // Explicit stop of the whole foreground device session retains its meaning.
 JNI_FN(stop)(nullptr,nullptr);
 assert(mediaStops==3 && cancellations==1 && disconnects==1);
 assert(destroys==0);
}
