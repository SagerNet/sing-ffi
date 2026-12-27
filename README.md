# sing-ffi

Native Swift, Kotlin and C# bindings for Go.

## Beyond gomobile

- Structs, fixed-size arrays and nested slices pass by value. A Go `[][]byte` maps to Swift `[Data]`, Kotlin `List<ByteArray>` and C# `byte[][]`.
- Swift async functions, Kotlin suspending functions and C# tasks propagate cancellation in both directions with Go's `context.Context`, across exported functions and host callbacks.
- Incremental builds skip binding generation, native linking and packaging when inputs and outputs are unchanged.
- Android builds with a minimum API level of 23 or higher automatically pack relocations to reduce native library size.
- One project builds Swift packages with XCFrameworks, Android AARs, Maven repositories and NuGet packages.

## Target-specific APIs

Bindings follow the Go exports of each target, including architecture and simulator variants. Swift packages select the matching API at compile time.

An Android AAR has one set of JVM classes. If all selected targets generate identical Kotlin bindings, sing-ffi builds one AAR. Otherwise, use `<name>-<abi>.aar` or the Maven artifact `<artifactId>-<abi>` for each Android build variant.

.NET projects and NuGet packages select bindings by runtime identifier (RID), defaulting to the SDK host. Use `dotnet build -r <rid>` to target another runtime. If the application sets `RuntimeIdentifier` locally, add `AdditionalProperties="RuntimeIdentifier=$(RuntimeIdentifier)"` to the `ProjectReference` to forward it to the bindings project.
