#include <jni.h>
#include <stdint.h>
#include <atomic>
#include <cstring>
#include <string>

extern "C" {
char* CrocEngineSavedCommand(uint64_t,char*);
char* CrocEngineSavedStatus(uint64_t);
uint64_t CrocEngineSavedBackground(char*);
int CrocEnginePushMedia(uint64_t,void*,int,uint64_t,int);
int CrocEngineReadMedia(uint64_t,void*,int,uint64_t*,int*);
char* CrocEngineMediaStatus(uint64_t);
char* CrocEnginePollRemoteInput(uint64_t);
char* CrocEngineAllowRemoteControl(uint64_t,int);
int CrocEngineMediaVideoFormat(uint64_t,int,int);
void CrocEngineFreeString(char*);
void CrocEngineMediaStop(uint64_t);
void CrocEngineDestroy(uint64_t);
int CrocEngineCancel(uint64_t,char*);
void CrocEngineDisconnectNearby(uint64_t);
char* CrocEnginePollPlatform();
void CrocEngineReplyPlatform(char*);
void CrocEngineBluetoothState(char*);
void CrocEngineDiscoveryNetworks(char*);
void CrocEngineBLESessionState(char*);
void CrocEngineWiFiDirectState(char*);
void CrocEngineObserveBLE(uint64_t,char*);
int CrocEngineTransferActive(uint64_t);
}
static std::atomic<uint64_t> handle{0};
#define JNI_FN(name) Java_com_tuanngthuet_croc_1nearby_1app_NativeBridge_##name
extern "C" JNIEXPORT void JNICALL JNI_FN(attach)(JNIEnv*,jobject,jlong value) {handle=value;}
extern "C" JNIEXPORT jboolean JNICALL JNI_FN(push)(JNIEnv* env,jobject,jobject buffer,jint length,jlong pts,jint flags) {
  auto ptr=env->GetDirectBufferAddress(buffer);
  if(!ptr || length<0 || length>env->GetDirectBufferCapacity(buffer))return false;
  return CrocEnginePushMedia(handle,ptr,length,pts,flags)!=0;
}
extern "C" JNIEXPORT jint JNICALL JNI_FN(read)(JNIEnv* env,jobject,jobject buffer,jlongArray metadata) {
  auto ptr=env->GetDirectBufferAddress(buffer);uint64_t pts=0;int flags=0;
  if(!ptr || env->GetArrayLength(metadata)<2)return 0;
  int n=CrocEngineReadMedia(handle,ptr,env->GetDirectBufferCapacity(buffer),&pts,&flags);
  jlong values[2]={(jlong)pts,flags};env->SetLongArrayRegion(metadata,0,2,values);return n;
}
extern "C" JNIEXPORT jstring JNICALL JNI_FN(status)(JNIEnv* env,jobject) {
  char* raw=CrocEngineMediaStatus(handle);jstring result=env->NewStringUTF(raw);CrocEngineFreeString(raw);return result;
}
// Capture/decoder callbacks must never retire the accepted device session.
extern "C" JNIEXPORT void JNICALL JNI_FN(stopMedia)(JNIEnv*,jobject) {CrocEngineMediaStop(handle);}
extern "C" JNIEXPORT void JNICALL JNI_FN(stop)(JNIEnv*,jobject) {CrocEngineMediaStop(handle);char all[]="";CrocEngineCancel(handle,all);CrocEngineDisconnectNearby(handle);}
extern "C" JNIEXPORT void JNICALL JNI_FN(destroy)(JNIEnv*,jobject) {CrocEngineDestroy(handle.exchange(0));}
extern "C" JNIEXPORT jstring JNICALL JNI_FN(platformPoll)(JNIEnv* env,jobject) {char* raw=CrocEnginePollPlatform();jstring result=env->NewStringUTF(raw);CrocEngineFreeString(raw);return result;}
extern "C" JNIEXPORT void JNICALL JNI_FN(platformReply)(JNIEnv* env,jobject,jstring value) {const char* raw=env->GetStringUTFChars(value,nullptr);CrocEngineReplyPlatform(const_cast<char*>(raw));env->ReleaseStringUTFChars(value,raw);}
extern "C" JNIEXPORT void JNICALL JNI_FN(bluetoothState)(JNIEnv* env,jobject,jstring value) {const char* raw=env->GetStringUTFChars(value,nullptr);CrocEngineBluetoothState(const_cast<char*>(raw));env->ReleaseStringUTFChars(value,raw);}
extern "C" JNIEXPORT void JNICALL JNI_FN(bleSessionState)(JNIEnv* env,jobject,jstring value) {const char* raw=env->GetStringUTFChars(value,nullptr);CrocEngineBLESessionState(const_cast<char*>(raw));env->ReleaseStringUTFChars(value,raw);}
extern "C" JNIEXPORT void JNICALL JNI_FN(wifiDirectState)(JNIEnv* env,jobject,jstring value) {const char* raw=env->GetStringUTFChars(value,nullptr);CrocEngineWiFiDirectState(const_cast<char*>(raw));env->ReleaseStringUTFChars(value,raw);}
extern "C" JNIEXPORT void JNICALL JNI_FN(observeBLE)(JNIEnv* env,jobject,jstring value) {const char* raw=env->GetStringUTFChars(value,nullptr);CrocEngineObserveBLE(handle,const_cast<char*>(raw));env->ReleaseStringUTFChars(value,raw);}
extern "C" JNIEXPORT jboolean JNICALL JNI_FN(transferActive)(JNIEnv*,jobject) {return CrocEngineTransferActive(handle)!=0;}

extern "C" JNIEXPORT void JNICALL JNI_FN(discoveryNetworks)(JNIEnv* env,jobject,jstring value) {const char* raw=env->GetStringUTFChars(value,nullptr);CrocEngineDiscoveryNetworks(const_cast<char*>(raw));env->ReleaseStringUTFChars(value,raw);}

// Go strings contain standard UTF-8; JNI NewStringUTF expects modified UTF-8.
static jstring utf8String(JNIEnv* env,const char* bytes) {
 if(!bytes)bytes="";
 auto array=env->NewByteArray(strlen(bytes));
 env->SetByteArrayRegion(array,0,strlen(bytes),reinterpret_cast<const jbyte*>(bytes));
 auto stringClass=env->FindClass("java/lang/String");
 auto constructor=env->GetMethodID(stringClass,"<init>","([BLjava/lang/String;)V");
 auto charset=env->NewStringUTF("UTF-8");
 auto result=static_cast<jstring>(env->NewObject(stringClass,constructor,array,charset));
 env->DeleteLocalRef(array);env->DeleteLocalRef(charset);env->DeleteLocalRef(stringClass);
 return result;
}
static std::string utf8Bytes(JNIEnv* env,jstring value) {
 auto stringClass=env->FindClass("java/lang/String");
 auto method=env->GetMethodID(stringClass,"getBytes","(Ljava/lang/String;)[B");
 auto charset=env->NewStringUTF("UTF-8");
 auto array=static_cast<jbyteArray>(env->CallObjectMethod(value,method,charset));
 std::string result(env->GetArrayLength(array),'\0');
 env->GetByteArrayRegion(array,0,result.size(),reinterpret_cast<jbyte*>(result.data()));
 env->DeleteLocalRef(array);env->DeleteLocalRef(charset);env->DeleteLocalRef(stringClass);
 return result;
}
extern "C" JNIEXPORT jstring JNICALL JNI_FN(pollRemoteInput)(JNIEnv* env,jobject) {
 char* raw=CrocEnginePollRemoteInput(handle);auto result=utf8String(env,raw);if(raw)CrocEngineFreeString(raw);return result;
}

extern "C" JNIEXPORT jboolean JNICALL JNI_FN(videoFormat)(JNIEnv*,jobject,jint width,jint height) {return CrocEngineMediaVideoFormat(handle,width,height)!=0;}

extern "C" JNIEXPORT void JNICALL JNI_FN(revokeRemoteControl)(JNIEnv*,jobject) {char* result=CrocEngineAllowRemoteControl(handle,0);if(result)CrocEngineFreeString(result);}

extern "C" JNIEXPORT jboolean JNICALL JNI_FN(savedBackground)(JNIEnv* env,jobject,jstring config) {
 auto raw=utf8Bytes(env,config);auto value=CrocEngineSavedBackground(raw.data());if(value)handle=value;return value!=0;
}
extern "C" JNIEXPORT jboolean JNICALL JNI_FN(savedWake)(JNIEnv* env,jobject,jstring token) {
 if(!handle.load())return false;
 char command[]="{\"operation\":\"wake\"}";char* result=CrocEngineSavedCommand(handle,command);if(result)CrocEngineFreeString(result);return true;
}
extern "C" JNIEXPORT jstring JNICALL JNI_FN(savedStatus)(JNIEnv* env,jobject) {char* raw=CrocEngineSavedStatus(handle);auto result=utf8String(env,raw?raw:"{}");if(raw)CrocEngineFreeString(raw);return result;}
extern "C" JNIEXPORT jstring JNICALL JNI_FN(savedCommand)(JNIEnv* env,jobject,jstring value) {auto raw=utf8Bytes(env,value);char* response=CrocEngineSavedCommand(handle,raw.data());auto result=utf8String(env,response?response:"{}");if(response)CrocEngineFreeString(response);return result;}
