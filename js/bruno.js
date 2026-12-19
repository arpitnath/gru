// The part of the Box that is Bruno's own code: its script classes, its assertion runtime and its test
// results, unchanged. gru supplies only what they need from a host.
const Bru = require('bruno-js/bru');
const BrunoRequest = require('bruno-js/bruno-request');
const BrunoResponse = require('bruno-js/bruno-response');
const AssertRuntime = require('bruno-js/runtime/assert-runtime');
const { createBruTestResultMethods } = require('bruno-js/utils/results');
const { cleanJson } = require('bruno-js/utils');
const chai = require('chai');
const { Buffer } = require('buffer');
const { mockDataFunctions } = require('@usebruno/common');

// dynamic generates one {{$name}} value from Bruno's own table. The faker library behind it is a separate part.
function dynamic(name) {
  const generate = mockDataFunctions[name];
  return generate ? { known: true, value: String(generate()) } : { known: false };
}

// Bruno's response class measures bodies with Buffer, which only Node has built in.
globalThis.Buffer = globalThis.Buffer || Buffer;

globalThis.Bruno = { Bru, BrunoRequest, BrunoResponse, AssertRuntime, createBruTestResultMethods, cleanJson, chai, dynamic };
