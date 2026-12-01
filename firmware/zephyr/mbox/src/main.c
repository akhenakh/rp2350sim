// Exercise Zephyr's raspberrypi,pico-mbox driver over the RP2350 SIO FIFO.
//
// The RP2350 Zephyr port builds a single-core image, so core 1 stays in the
// bootrom and echoes each FIFO word back. That is enough to check the driver
// path the emulator has to model: init, MTU, IRQ 25, send, callback and the
// oversized-message error.
#include <zephyr/kernel.h>
#include <zephyr/device.h>
#include <zephyr/drivers/mbox.h>

static volatile uint32_t rxCount;
static volatile uint32_t rxData;
static volatile uint32_t rxSize;
static K_SEM_DEFINE(rxSem, 0, 4);

static void rxCallback(const struct device *dev, mbox_channel_id_t channel,
		       void *userData, struct mbox_msg *data)
{
	ARG_UNUSED(dev);
	ARG_UNUSED(channel);
	ARG_UNUSED(userData);

	rxCount++;
	rxSize = data->size;
	if (data->size == 4) {
		rxData = *(const uint32_t *)data->data;
	}
	k_sem_give(&rxSem);
}

int main(void)
{
	const struct device *const mbox = DEVICE_DT_GET(DT_NODELABEL(mbox));

	printk("mbox ready=%d\n", device_is_ready(mbox));
	if (!device_is_ready(mbox)) {
		return 0;
	}
	printk("mbox mtu=%d channels=%d\n", mbox_mtu_get(mbox),
	       mbox_max_channels_get(mbox));
	printk("mbox callback=%d\n", mbox_register_callback(mbox, 0, rxCallback, NULL));
	printk("mbox enable=%d\n", mbox_set_enabled(mbox, 0, true));

	uint32_t value = 0x12345678;
	struct mbox_msg msg = {.data = &value, .size = sizeof(value)};
	printk("mbox send=%d\n", mbox_send(mbox, 0, &msg));

	if (k_sem_take(&rxSem, K_MSEC(500)) == 0) {
		printk("mbox rx count=%u size=%u data=%08x\n", rxCount, rxSize,
		       rxData);
	} else {
		printk("mbox rx timeout\n");
	}

	uint8_t large[8];
	struct mbox_msg big = {.data = large, .size = sizeof(large)};
	printk("mbox oversize=%d\n", mbox_send(mbox, 0, &big));
	printk("mbox disable=%d\n", mbox_set_enabled(mbox, 0, false));
	printk("mbox done\n");
	return 0;
}
