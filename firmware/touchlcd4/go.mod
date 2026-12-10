module touchlcd4

go 1.25

require (
	github.com/akhenakh/rp2350sim/drivers/gt911 v0.0.0
	github.com/akhenakh/rp2350sim/drivers/pcf85063 v0.0.0
	tinygo.org/x/drivers v0.37.0
)

require github.com/google/shlex v0.0.0-20191202100458-e7afc7fbc510 // indirect

replace github.com/akhenakh/rp2350sim/drivers/gt911 => ../../drivers/gt911

replace github.com/akhenakh/rp2350sim/drivers/pcf85063 => ../../drivers/pcf85063
