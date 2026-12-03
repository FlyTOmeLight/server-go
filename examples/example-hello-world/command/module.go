package command

import (
	"context"
	"fmt"

	"github.com/FlyTOmeLight/server-go/cli"
	"github.com/spf13/cobra"

	sdk "github.com/FlyTOmeLight/server-go/examples/example-hello-world/sdk/go/helloworldv1"
)

type ModuleCommandBuilder struct{}

var _ cli.CommandBuilder = &ModuleCommandBuilder{}

func (b *ModuleCommandBuilder) NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "module",
		Run:     func(cmd *cobra.Command, args []string) {},
		Example: cli.DefaultName() + " module create --name xx",
	}

	cmd.AddCommand(createModuleCommand())
	cmd.AddCommand(listModuleCommand())
	cmd.AddCommand(getModuleCommand())
	cmd.AddCommand(updateModuleCommand())
	cmd.AddCommand(deleteModuleCommand())

	applyModule(cmd)

	return cmd
}

func createModuleCommand() *cobra.Command {
	var req sdk.CreateModuleRequest

	cmd := &cobra.Command{
		Use:   "create",
		Short: "create module",
		RunE: func(cmd *cobra.Command, args []string) error {
			return createModule(cmd.Context(), &req)
		},
		Example: cli.DefaultName() + " module create --name=xx --project-id=project1",
	}

	cmd.Flags().StringVar(&req.ProjectID, "project-id", "", "Project ID (required)")
	_ = cmd.MarkFlagRequired("project-id")
	cmd.Flags().StringVar(&req.Name, "name", "", " Module name (required)")
	cmd.Flags().StringVar(&req.Description, "description", "", " Module description")

	_ = cmd.MarkFlagRequired("name")

	return cmd
}

func listModuleCommand() *cobra.Command {
	var req sdk.ListModuleRequest
	cmd := &cobra.Command{
		Use:   "list",
		Short: "list module",
		RunE: func(cmd *cobra.Command, args []string) error {
			return listModule(cmd.Context(), &req)
		},
		Example: cli.DefaultName() + " module list",
	}

	cmd.Flags().IntVar(&req.PageSize, "page-size", 10, " Module list page size")
	cmd.Flags().IntVar(&req.PageNo, "page-no", 1, " Module list page no ")
	cmd.Flags().StringVar(&req.Order, "order", "", " Module list order")
	cmd.Flags().StringVar(&req.OrderBy, "order-by", "", " Module list order by")
	cmd.Flags().StringVar(&req.Filter, "filter", "", " Module list filter")

	return cmd
}

func getModuleCommand() *cobra.Command {
	var req sdk.GetModuleRequest

	cmd := &cobra.Command{
		Use:   "get",
		Short: "get module",
		RunE: func(cmd *cobra.Command, args []string) error {
			return getModule(cmd.Context(), &req)
		},
		Example: cli.DefaultName() + " module get --id=xx",
	}

	cmd.Flags().StringVar(&req.ID, "id", "", " Module id (required)")
	_ = cmd.MarkFlagRequired("id")

	return cmd
}

func updateModuleCommand() *cobra.Command {
	var req sdk.UpdateModuleRequest
	var description string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "update module",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Lookup("description").Changed {
				req.Description = &description
			}
			return updateModule(cmd.Context(), &req)
		},
		Example: cli.DefaultName() + " module update --id=xx --description=update",
	}

	cmd.Flags().StringVar(&req.ID, "id", "", " Module id (required)")
	cmd.Flags().StringVar(&description, "description", "", " Module description")

	_ = cmd.MarkFlagRequired("id")

	return cmd
}

func deleteModuleCommand() *cobra.Command {
	var req sdk.DeleteModuleRequest

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "delete module",
		RunE: func(cmd *cobra.Command, args []string) error {
			return deleteModule(cmd.Context(), &req)
		},
		Example: cli.DefaultName() + " module delete --id=xx",
	}

	cmd.Flags().StringVar(&req.ID, "id", "", " Module id (required)")
	_ = cmd.MarkFlagRequired("id")

	return cmd
}

func createModule(ctx context.Context, req *sdk.CreateModuleRequest) error {
	client, err := initClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	resp, err := client.CreateModule(ctx, req)
	if err != nil {
		return err
	}
	cli.PrintJSON(resp)

	return nil
}

func listModule(ctx context.Context, req *sdk.ListModuleRequest) error {
	client, err := initClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	resp, err := client.ListModule(ctx, req)
	if err != nil {
		return err
	}
	cli.PrintJSON(resp)

	return nil
}

func getModule(ctx context.Context, req *sdk.GetModuleRequest) error {
	client, err := initClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	resp, err := client.GetModule(ctx, req)
	if err != nil {
		return err
	}
	cli.PrintJSON(resp)

	return nil
}

func updateModule(ctx context.Context, req *sdk.UpdateModuleRequest) error {
	client, err := initClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	err = client.UpdateModule(ctx, req)
	if err != nil {
		return err
	}

	fmt.Println()
	return nil
}

func deleteModule(ctx context.Context, req *sdk.DeleteModuleRequest) error {
	client, err := initClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	err = client.DeleteModule(ctx, req)
	if err != nil {
		return err
	}

	fmt.Println()
	return nil
}

func applyModule(cmd *cobra.Command) {
	var req sdk.CreateModuleRequest
	cli.RegisterCommandApplyHandler(cmd, "Module", &req, func(ctx context.Context, args any) error {
		return createModule(ctx, args.(*sdk.CreateModuleRequest))
	})
}
