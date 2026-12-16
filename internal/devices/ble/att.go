package ble

// ATT protocol opcodes.
const (
	attErrorResponse         byte = 0x01
	attExchangeMTUReq        byte = 0x02
	attExchangeMTURsp        byte = 0x03
	attFindInfoReq           byte = 0x04
	attFindInfoRsp           byte = 0x05
	attFindByTypeValueReq    byte = 0x06
	attFindByTypeValueRsp    byte = 0x07
	attReadByTypeReq         byte = 0x08
	attReadByTypeRsp         byte = 0x09
	attReadReq               byte = 0x0A
	attReadRsp               byte = 0x0B
	attReadBlobReq           byte = 0x0C
	attReadBlobRsp           byte = 0x0D
	attReadMultipleReq       byte = 0x0E
	attReadMultipleRsp       byte = 0x0F
	attReadByGroupReq        byte = 0x10
	attReadByGroupRsp        byte = 0x11
	attWriteReq              byte = 0x12
	attWriteRsp              byte = 0x13
	attPrepareWriteReq       byte = 0x16
	attPrepareWriteRsp       byte = 0x17
	attExecuteWriteReq       byte = 0x18
	attExecuteWriteRsp       byte = 0x19
	attHandleValueNotify     byte = 0x1B
	attHandleValueIndication byte = 0x1D
	attHandleConfirmation    byte = 0x1E
	attWriteCommand          byte = 0x52
)

// ATT error codes.
const (
	attErrInvalidHandle       byte = 0x01
	attErrReadNotPermitted    byte = 0x02
	attErrWriteNotPermitted   byte = 0x03
	attErrInvalidPDU          byte = 0x04
	attErrInsufficientAuth    byte = 0x05
	attErrRequestNotSupported byte = 0x06
	attErrInvalidOffset       byte = 0x07
	attErrInsufficientEncrypt byte = 0x0F
	attErrAttributeNotFound   byte = 0x0A
)

// GATT attribute type UUIDs.
const (
	gattPrimaryServiceUUID uint16 = 0x2800
	gattCharacteristicUUID uint16 = 0x2803
	gattClientConfigUUID   uint16 = 0x2902
)
