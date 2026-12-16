cmake_minimum_required(VERSION 3.13)

if (NOT DEFINED ENV{PICO_SDK_PATH})
    message(FATAL_ERROR "set PICO_SDK_PATH to the pico-sdk checkout")
endif()

include($ENV{PICO_SDK_PATH}/pico_sdk_init.cmake)

project(rp2350sim_ble C CXX ASM)
set(CMAKE_C_STANDARD 11)

pico_sdk_init()

# Stock Pico W BTstack GATT client. It scans for the Environmental Sensing
# service, connects, discovers the temperature characteristic, enables
# notifications and prints the values. The emulator's virtual BLE controller
# answers below the CYW43 HCI boundary.
add_executable(ble_temp_reader client.c)
target_link_libraries(ble_temp_reader
    pico_stdlib
    pico_btstack_ble
    pico_btstack_cyw43
    pico_cyw43_arch_none
    )
target_include_directories(ble_temp_reader PRIVATE ${CMAKE_CURRENT_LIST_DIR})

pico_enable_stdio_uart(ble_temp_reader 1)
pico_enable_stdio_usb(ble_temp_reader 0)

pico_add_extra_outputs(ble_temp_reader)

# Stock Pico W BTstack GATT server (peripheral): advertises the Environmental
# Sensing service and notifies temperature changes.
add_executable(ble_temp_server server/server.c)
target_link_libraries(ble_temp_server
    pico_stdlib
    pico_btstack_ble
    pico_btstack_cyw43
    pico_cyw43_arch_none
    hardware_adc
    )
target_include_directories(ble_temp_server PRIVATE
    ${CMAKE_CURRENT_LIST_DIR}
    ${CMAKE_CURRENT_LIST_DIR}/server
    )
pico_btstack_make_gatt_header(ble_temp_server PRIVATE
    "${CMAKE_CURRENT_LIST_DIR}/server/temp_sensor.gatt")

pico_enable_stdio_uart(ble_temp_server 1)
pico_enable_stdio_usb(ble_temp_server 0)

pico_add_extra_outputs(ble_temp_server)

# Secure connections variants (SECURITY_SETTING 0 = Just Works, no MITM).
add_executable(ble_secure_temp_server secure/server.c)
target_link_libraries(ble_secure_temp_server
    pico_stdlib
    pico_btstack_ble
    pico_btstack_cyw43
    pico_cyw43_arch_none
    hardware_adc
    )
target_include_directories(ble_secure_temp_server PRIVATE
    ${CMAKE_CURRENT_LIST_DIR}
    ${CMAKE_CURRENT_LIST_DIR}/secure
    )
target_compile_definitions(ble_secure_temp_server PRIVATE SECURITY_SETTING=0)
pico_btstack_make_gatt_header(ble_secure_temp_server PRIVATE
    "${CMAKE_CURRENT_LIST_DIR}/secure/temp_sensor.gatt")

pico_enable_stdio_uart(ble_secure_temp_server 1)
pico_enable_stdio_usb(ble_secure_temp_server 0)

pico_add_extra_outputs(ble_secure_temp_server)

add_executable(ble_secure_temp_client secure/client.c)
target_link_libraries(ble_secure_temp_client
    pico_stdlib
    pico_btstack_ble
    pico_btstack_cyw43
    pico_cyw43_arch_none
    hardware_adc
    )
target_include_directories(ble_secure_temp_client PRIVATE
    ${CMAKE_CURRENT_LIST_DIR}
    ${CMAKE_CURRENT_LIST_DIR}/secure
    )
target_compile_definitions(ble_secure_temp_client PRIVATE SECURITY_SETTING=0)

pico_enable_stdio_uart(ble_secure_temp_client 1)
pico_enable_stdio_usb(ble_secure_temp_client 0)

pico_add_extra_outputs(ble_secure_temp_client)
