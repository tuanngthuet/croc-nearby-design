cmake_minimum_required(VERSION 3.22.1)
project(croc_native)
add_library(croc_engine SHARED IMPORTED)
set_target_properties(croc_engine PROPERTIES
  IMPORTED_LOCATION "${CMAKE_CURRENT_SOURCE_DIR}/../jniLibs/${ANDROID_ABI}/libcroc_engine.so"
  IMPORTED_NO_SONAME TRUE)
add_library(croc_native SHARED native_bridge.cpp)
target_link_libraries(croc_native croc_engine log)
target_link_options(croc_native PRIVATE "-Wl,-z,max-page-size=16384")
