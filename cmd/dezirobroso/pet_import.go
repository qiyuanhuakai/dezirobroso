package main

import (
	"context"
	"dezirobroso/internal/petimport"
	"errors"
	"flag"
)

// Import keeps the original binary sections verbatim. The desktop player
// supplies the new control assignments. No vector source is synthesized.
func runPetImport(args []string) error {
	c := flag.NewFlagSet("pet-import", flag.ContinueOnError)
	out := c.String("out", "", "new .dzpet")
	rolesPath := c.String("roles", "", "JSON map of parameter names to desktop roles")
	if err := c.Parse(args); err != nil {
		return err
	}
	if c.NArg() != 1 || *out == "" {
		return errors.New("expected pet-import [-roles FILE] -out NEW.dzpet MODEL.inp|MODEL.inx")
	}
	report, err := petimport.Import(context.Background(), c.Arg(0), *rolesPath, *out)
	if err != nil {
		return err
	}
	return printJSON(report)
}
