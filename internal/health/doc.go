// Package health contains the decode -> validate -> emit pipeline components
// for the AWS Health Event Lambda: envelope/detail decoders, the required-field
// validator, timestamp parser, duration calculator, description selector,
// record builders, log writer, and metric emitter.
//
// The concrete implementations are added by subsequent tasks; this file
// establishes the package so the module builds and the layout is stable.
package health
