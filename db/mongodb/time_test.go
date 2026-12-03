package mongodb

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTimeBSON(t *testing.T) {
	type document struct {
		CreatedAt Time `bson:"created_at"`
		UpdatedAt Time `bson:"updated_at"`
	}
	created := time.Date(2025, 1, 9, 7, 2, 42, 123456789, time.UTC)
	updated := created.Add(time.Hour)

	t.Run("round trip", func(t *testing.T) {
		original := document{CreatedAt: Time(created), UpdatedAt: Time(updated)}
		data, err := bson.Marshal(original)
		require.NoError(t, err)
		var raw bson.M
		require.NoError(t, bson.Unmarshal(data, &raw))
		require.Equal(t, bson.M{"created_at": created.UnixNano(), "updated_at": updated.UnixNano()}, raw)
		var decoded document
		require.NoError(t, bson.Unmarshal(data, &decoded))
		require.Equal(t, original, decoded)
	})

	t.Run("read existing nanosecond timestamps", func(t *testing.T) {
		data, err := bson.Marshal(bson.M{"created_at": created.UnixNano(), "updated_at": int64(0)})
		require.NoError(t, err)
		var decoded document
		require.NoError(t, bson.Unmarshal(data, &decoded))
		require.Equal(t, created, time.Time(decoded.CreatedAt))
		require.Equal(t, time.Unix(0, 0).UTC(), time.Time(decoded.UpdatedAt))
	})

	t.Run("map values and zero time", func(t *testing.T) {
		data, err := bson.Marshal(bson.M{"created_at": Time(created), "updated_at": Time{}})
		require.NoError(t, err)
		require.Equal(t, created.UnixNano(), bson.Raw(data).Lookup("created_at").Int64())
		require.Equal(t, bson.TypeNull, bson.Raw(data).Lookup("updated_at").Type)
		decoded := document{UpdatedAt: Time(updated)}
		require.NoError(t, bson.Unmarshal(data, &decoded))
		require.Equal(t, document{CreatedAt: Time(created)}, decoded)
	})

	t.Run("read BSON datetime", func(t *testing.T) {
		data, err := bson.Marshal(bson.M{"created_at": bson.NewDateTimeFromTime(created)})
		require.NoError(t, err)
		var decoded document
		require.NoError(t, bson.Unmarshal(data, &decoded))
		require.Equal(t, created.Truncate(time.Millisecond), time.Time(decoded.CreatedAt))
	})

	t.Run("reject unsupported types", func(t *testing.T) {
		data, err := bson.Marshal(bson.M{"created_at": "2025-01-09"})
		require.NoError(t, err)
		var decoded document
		require.ErrorContains(t, bson.Unmarshal(data, &decoded), "unsupported BSON type string")
	})
}
