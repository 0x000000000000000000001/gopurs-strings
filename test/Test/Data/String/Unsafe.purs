module Test.Data.String.Unsafe (testStringUnsafe) where

import Prelude

import Data.Enum (fromEnum)
import Data.String.CodeUnits as SCU
import Data.String.Unsafe as SU
import Effect (Effect)
import Effect.Console (log)
import Test.Assert (assertEqual, assertThrows)

testStringUnsafe :: Effect Unit
testStringUnsafe = do
  log "charAt"
  assertEqual
    { actual: SU.charAt 0 "ab"
    , expected: 'a'
    }
  assertEqual
    { actual: SU.charAt 1 "ab"
    , expected: 'b'
    }
  assertEqual
    { actual: SU.charAt 1 "aé漢"
    , expected: 'é'
    }
  assertEqual
    { actual: SU.charAt 2 "aé漢"
    , expected: '漢'
    }
  assertEqual
    { actual: SU.charAt 0 "a😀z"
    , expected: 'a'
    }
  assertEqual
    { actual: fromEnum (SU.charAt 1 "a😀z")
    , expected: 0xd83d
    }
  assertEqual
    { actual: fromEnum (SU.charAt 2 "a😀z")
    , expected: 0xde00
    }
  assertEqual
    { actual: SU.charAt 3 "a😀z"
    , expected: 'z'
    }
  assertEqual
    { actual: fromEnum (SU.charAt 0 (SCU.take 1 "😀"))
    , expected: 0xd83d
    }
  assertEqual
    { actual: fromEnum (SU.charAt 0 (SCU.drop 1 "😀"))
    , expected: 0xde00
    }
  assertThrows \_ -> SU.charAt (-1) "ab"
  assertThrows \_ -> SU.charAt 2 "ab"
  assertThrows \_ -> SU.charAt 0 ""

  log "char"
  assertEqual
    { actual: SU.char "a"
    , expected: 'a'
    }
  assertEqual
    { actual: SU.char "é"
    , expected: 'é'
    }
  assertEqual
    { actual: SU.char "漢"
    , expected: '漢'
    }
  assertEqual
    { actual: fromEnum (SU.char (SCU.take 1 "😀"))
    , expected: 0xd83d
    }
  assertEqual
    { actual: fromEnum (SU.char (SCU.drop 1 "😀"))
    , expected: 0xde00
    }
  assertThrows \_ -> SU.char ""
  assertThrows \_ -> SU.char "ab"
  assertThrows \_ -> SU.char "😀"
