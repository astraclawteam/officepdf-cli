package main

import "reflect"

// setMarkItDownProjectPhase keeps the importer compatible with OfficeProject
// schemas both before and after the optional projectPhase field was introduced.
func setMarkItDownProjectPhase(goal *officeProjectGoal, phase string) {
	value := reflect.ValueOf(goal)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return
	}
	field := value.Elem().FieldByName("ProjectPhase")
	if field.IsValid() && field.CanSet() && field.Kind() == reflect.String {
		field.SetString(phase)
	}
}
