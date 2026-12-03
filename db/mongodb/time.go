package mongodb

import (
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// Time stores nonzero times as BSON int64 Unix nanoseconds and zero times as BSON Null.
type Time time.Time

func (t Time) MarshalBSONValue() (byte, []byte, error) {
	value := time.Time(t)
	if value.IsZero() {
		return byte(bson.TypeNull), nil, nil
	}
	return byte(bson.TypeInt64), bsoncore.AppendInt64(nil, value.UnixNano()), nil
}

// UnmarshalBSONValue accepts Unix nanoseconds, BSON DateTime, Null, and legacy empty documents.
func (t *Time) UnmarshalBSONValue(bt byte, data []byte) error {
	switch bson.Type(bt) {
	case bson.TypeNull:
		*t = Time{}
	case bson.TypeEmbeddedDocument:
		if string(data) != "\x05\x00\x00\x00\x00" {
			return errors.New("mongodb.Time: expected an empty legacy BSON document")
		}
		*t = Time{}
	case bson.TypeInt64:
		nanos, _, ok := bsoncore.ReadInt64(data)
		if !ok {
			return errors.New("mongodb.Time: invalid BSON int64 payload")
		}
		*t = Time(time.Unix(0, nanos).UTC())
	case bson.TypeDateTime:
		millis, _, ok := bsoncore.ReadDateTime(data)
		if !ok {
			return errors.New("mongodb.Time: invalid BSON DateTime payload")
		}
		*t = Time(time.UnixMilli(millis).UTC())
	default:
		return fmt.Errorf("mongodb.Time: unsupported BSON type %s", bson.Type(bt))
	}
	return nil
}
