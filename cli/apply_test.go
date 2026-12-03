package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	serrors "github.com/FlyTOmeLight/server-go/errors"
)

type ArtifactContent struct {
	// URI 版本文件路径
	URI string `json:"uri" binding:"required,uri,max=512" example:"s3://aiqa/store/workspaces/ws1/modelstores/ms1/models/model1/1"`

	// Description 版本描述
	Description string `json:"description" binding:"max=255" example:"artifact description"`

	// Alias 版本别名，如default, latest
	Alias []string `json:"alias" example:"[default]"`

	// Tags 版本标签 [key:value]
	Tags map[string]string `json:"tags"`

	// Metadata 版本基本信息
	Metadata any `json:"metadata"`
}

type CreateModelRequest struct {
	// WorkspaceID 工作区 id
	WorkspaceID string `uri:"workspaceID" example:"ws01"`

	// ModelStoreName 模型仓库名称
	ModelStoreName string `uri:"modelStoreName" example:"ms01"`

	// LocalName 系统名称
	LocalName string `json:"localName" binding:"required,localname" example:"model01"`

	// DisplayName 模型名称
	DisplayName string `json:"displayName" binding:"max=100" example:"模型01"`

	// Description 模型描述
	Description string `json:"description" binding:"max=255" example:"model description"`

	// Category 模型类别
	Category string `json:"category" binding:"required,max=105,category" example:"Image/OCR"`

	// ModelFormat 模型文件框架类型
	ModelFormats []string `json:"modelFormats" binding:"required,min=1" example:"[PaddlePaddle]"`

	// nolint
	// SchemaUri 模型对应的预测服务的接口文档地址
	SchemaUri string `json:"schemaUri" binding:"omitempty,uri"`

	// Artifact 模型版本
	Artifact ArtifactContent `json:"artifact"`
}

type ApplyModelRequest struct {
	CreateModelRequest `json:",inline"`
	LocationStyle      string `json:"locationStyle"`
}

func TestApply(t *testing.T) {
	f, err := os.OpenFile("testdata/apply.yaml", 0, os.ModePerm)
	if err != nil {
		t.Fatal(err)
	}

	var spec *CommandSpec
	d := yaml.NewDecoder(f)
	for d.Decode(&spec) == nil {
		if spec == nil {
			continue
		}

		var metadata ApplyModelRequest
		buf, err := json.Marshal(spec.Metadata)
		if err != nil {
			t.Fatal(err)
		}
		err = json.Unmarshal(buf, &metadata)
		if err != nil {
			continue
		}
		t.Log(metadata)
	}
	t.Log(spec)
}

func TestApplyRequiresInputAndJoinsErrors(t *testing.T) {
	unconfigured := NewCommandLineWithName("apply-test")
	unconfigured.Root.SetArgs([]string{"apply"})
	require.ErrorContains(t, unconfigured.ExecuteContext(t.Context()), "requires --filename")

	firstErr, secondErr := errors.New("first failed"), errors.New("second failed")
	dir := t.TempDir()
	first := filepath.Join(dir, "first.yaml")
	second := filepath.Join(dir, "second.yml")
	require.NoError(t, os.WriteFile(first, []byte("kind: failfirst\n---\nkind: conflict\n"), 0o600))
	require.NoError(t, os.WriteFile(second, []byte("kind: failsecond\n"), 0o600))
	for _, args := range [][]string{{"apply", "-f", first, "-f", second}, {"apply", "-d", dir}} {
		line := configuredLine(t, "http://localhost:1")
		line.handlers["failfirst"] = &ApplyHandler{
			input:   &struct{}{},
			handler: func(any) error { return firstErr },
		}
		line.handlers["failsecond"] = &ApplyHandler{
			input:   &struct{}{},
			handler: func(any) error { return secondErr },
		}
		line.handlers["conflict"] = &ApplyHandler{input: &struct{}{}, handler: func(any) error {
			return serrors.NewError(http.StatusConflict, "AlreadyExists", "already exists")
		}}
		line.Root.SetArgs(args)
		err := line.ExecuteContext(t.Context())
		require.ErrorIs(t, err, firstErr)
		require.ErrorIs(t, err, secondErr)
		require.NotContains(t, err.Error(), "already exists")
	}
}

func TestApplyRejectsInvalidHandlers(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   any
		handler HandlerFunc
		want    string
	}{
		{name: "nil handler", input: &struct{}{}, want: "must not be nil"},
		{name: "nil input", handler: func(any) error { return nil }, want: "non-nil struct pointer"},
		{name: "typed nil", input: (*struct{})(nil), handler: func(any) error { return nil }, want: "non-nil struct pointer"},
		{name: "struct value", input: struct{}{}, handler: func(any) error { return nil }, want: "non-nil struct pointer"},
		{name: "scalar pointer", input: new(int), handler: func(any) error { return nil }, want: "non-nil struct pointer"},
	} {
		t.Run(test.name, func(t *testing.T) {
			const kind = "InvalidRegistration"
			require.ErrorContains(t, RegisterApplyHandler(kind, test.input, test.handler), test.want)
			_, err := GetApplyHandler(kind)
			require.Error(t, err)

			var contextHandler func(context.Context, any) error
			if test.handler != nil {
				contextHandler = func(_ context.Context, input any) error { return test.handler(input) }
			}
			cmd := &cobra.Command{}
			require.ErrorContains(
				t,
				RegisterCommandApplyHandler(cmd, kind, test.input, contextHandler),
				test.want,
			)
			require.Nil(t, cmd.Context())

			h := &ApplyHandler{input: test.input, handler: test.handler}
			require.ErrorContains(t, h.Handle(kind, nil), test.want)
		})
	}
	var nilHandler *ApplyHandler
	require.ErrorContains(t, nilHandler.Handle("nil", nil), "must not be nil")
}

func TestApplyResetsInputsAndWritesToCommandOutput(t *testing.T) {
	line := configuredLine(t, "http://localhost:1")
	var output bytes.Buffer
	line.Root.SetOut(&output)
	calls := 0
	line.Append(testCommandBuilder{newCommand: func() *cobra.Command {
		cmd := &cobra.Command{Use: "domain"}
		require.NoError(
			t,
			RegisterCommandApplyHandler(
				cmd,
				"Resource",
				&struct{}{},
				func(_ context.Context, input any) error {
					require.NotNil(t, input.(*struct{}))
					calls++
					return nil
				},
			),
		)
		return cmd
	}})
	dir := t.TempDir()
	file := filepath.Join(dir, "file.yaml")
	require.NoError(t, os.WriteFile(file, []byte("kind: Resource\n"), 0o600))

	line.Root.SetArgs([]string{"apply", "-f", file, "--invalid-flag"})
	require.Error(t, line.ExecuteContext(t.Context()))
	line.Root.SetArgs([]string{"apply", "-f", file, "--help"})
	require.NoError(t, line.ExecuteContext(t.Context()))
	require.Zero(t, calls)

	for _, args := range [][]string{{"apply", "-f", file}, {"apply", "-d", dir}, {"apply", "-f", file}} {
		output.Reset()
		line.Root.SetArgs(args)
		require.NoError(t, line.ExecuteContext(t.Context()))
		require.Contains(t, output.String(), "Apply succeeded: 1")
		require.Contains(t, output.String(), "Apply Successful!")
	}
	require.Equal(t, 3, calls)
}
